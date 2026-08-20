package tdx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type Client struct {
	config         Config
	backend        nativeBackend
	installationMu sync.RWMutex
	closed         atomic.Bool
}

func Open(ctx context.Context, config Config) (*Client, error) {
	normalized, err := config.normalized()
	if err != nil {
		return nil, err
	}
	pool, err := newProcessPool(ctx, normalized)
	if err != nil {
		return nil, err
	}
	return &Client{config: normalized, backend: pool}, nil
}

func newClientWithBackend(config Config, backend nativeBackend) *Client {
	if config.DefaultTimeout <= 0 {
		config.DefaultTimeout = time.Minute
	}
	return &Client{config: config, backend: backend}
}

func (client *Client) Close(ctx context.Context) error {
	if !client.closed.CompareAndSwap(false, true) {
		return nil
	}
	return client.backend.Close(ctx)
}

func (client *Client) Stats() PoolStats {
	if client == nil || client.backend == nil {
		return PoolStats{}
	}
	return client.backend.Stats()
}

type Response struct {
	ErrorID string
	Message string
	Value   json.RawMessage
	Raw     json.RawMessage
	Fields  map[string]json.RawMessage
}

func parseResponse(operation CapabilityID, raw json.RawMessage, accepted ...string) (Response, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Response{}, fmt.Errorf("%w: decode %s response: %v", ErrProtocol, operation, err)
	}
	if fields == nil {
		return Response{}, fmt.Errorf("%w: %s response is not an object", ErrProtocol, operation)
	}
	errorID, err := responseScalar(fields["ErrorId"])
	if err != nil {
		return Response{}, fmt.Errorf("%w: %s response has invalid ErrorId: %v", ErrProtocol, operation, err)
	}
	message, _ := responseScalar(fields["Error"])
	if message == "" {
		message, _ = responseScalar(fields["Msg"])
	}
	allowed := errorID == "0"
	for _, id := range accepted {
		allowed = allowed || errorID == id
	}
	if !allowed {
		return Response{}, &VendorError{Operation: operation, ErrorID: errorID, Message: message, Raw: bytes.Clone(raw)}
	}
	return Response{ErrorID: errorID, Message: message, Value: bytes.Clone(fields["Value"]), Raw: bytes.Clone(raw), Fields: fields}, nil
}

func responseScalar(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", errors.New("missing scalar")
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return "", err
		}
		return value, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	switch value := value.(type) {
	case json.Number:
		return value.String(), nil
	case bool:
		return strconv.FormatBool(value), nil
	default:
		return "", fmt.Errorf("unsupported scalar %T", value)
	}
}

func (client *Client) invoke(ctx context.Context, capability CapabilityID, payload any, accepted ...string) (Response, error) {
	if client == nil || client.backend == nil || client.closed.Load() {
		return Response{}, ErrClosed
	}
	descriptor, exists := Capability(capability)
	if !exists {
		return Response{}, &CapabilityError{Capability: capability, Reason: "not present in capability catalog"}
	}
	if descriptor.Execution == ExecutionLocal {
		return Response{}, &CapabilityError{Capability: capability, Reason: "local capability has no DLL invocation"}
	}
	if err := client.checkSafety(descriptor, ""); err != nil {
		return Response{}, err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Response{}, fmt.Errorf("encode %s request: %w", capability, err)
	}
	callContext, cancel, timeoutMS := client.callContext(ctx)
	defer cancel()
	call := func() (json.RawMessage, error) {
		return client.backend.Invoke(callContext, nativeInvocation{Capability: capability, Export: descriptor.DLLExport, Payload: encoded, TimeoutMS: timeoutMS})
	}
	var raw json.RawMessage
	if descriptor.Execution == ExecutionInstallationWrite {
		client.installationMu.Lock()
		raw, err = call()
		client.installationMu.Unlock()
	} else {
		client.installationMu.RLock()
		raw, err = call()
		client.installationMu.RUnlock()
	}
	if err != nil {
		return Response{}, err
	}
	return parseResponse(capability, raw, accepted...)
}

func (client *Client) checkSafety(descriptor CapabilityDescriptor, account string) error {
	disabled := func(reason string) error {
		return &CapabilityError{Capability: descriptor.ID, Reason: reason, Disabled: true}
	}
	switch descriptor.Risk {
	case RiskClientWrite:
		if !client.config.Safety.AllowClientWrites {
			return disabled("client writes require Safety.AllowClientWrites")
		}
	case RiskSensitive:
		if !client.config.Safety.AllowAccountRead {
			return disabled("account reads require Safety.AllowAccountRead")
		}
	case RiskTrading:
		if !client.config.Safety.AllowTrading {
			return disabled("trading requires Safety.AllowTrading")
		}
	case RiskSource:
		if !client.config.Safety.AllowSourceSend {
			return disabled("source transfer requires Safety.AllowSourceSend")
		}
	}
	if account != "" && len(client.config.Safety.AllowedAccounts) > 0 {
		for _, allowed := range client.config.Safety.AllowedAccounts {
			if account == allowed {
				return nil
			}
		}
		return disabled("account is not in Safety.AllowedAccounts")
	}
	return nil
}

func (client *Client) callContext(ctx context.Context) (context.Context, context.CancelFunc, uint32) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, exists := ctx.Deadline(); !exists {
		ctx, cancel := context.WithTimeout(ctx, client.config.DefaultTimeout)
		return ctx, cancel, timeoutMilliseconds(ctx)
	}
	return ctx, func() {}, timeoutMilliseconds(ctx)
}

func timeoutMilliseconds(ctx context.Context) uint32 {
	deadline, exists := ctx.Deadline()
	if !exists {
		return uint32((time.Minute).Milliseconds())
	}
	milliseconds := time.Until(deadline).Milliseconds()
	if milliseconds < 1 {
		return 1
	}
	if milliseconds > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(milliseconds)
}

type Session struct {
	client   *Client
	lease    nativeLease
	released atomic.Bool
}

func (client *Client) NewSession(ctx context.Context) (*Session, error) {
	if client == nil || client.backend == nil || client.closed.Load() {
		return nil, ErrClosed
	}
	lease, err := client.backend.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	return &Session{client: client, lease: lease}, nil
}

func (session *Session) Metadata() WorkerStatus {
	if session == nil || session.lease == nil {
		return WorkerStatus{}
	}
	metadata := session.lease.Metadata()
	leased := !session.released.Load()
	return WorkerStatus{Slot: metadata.Slot, Generation: metadata.Generation, PID: metadata.PID, RunID: metadata.RunID, Ready: leased && session.lease.Err() == nil, Leased: leased}
}

func (session *Session) Close() error {
	if session == nil || !session.released.CompareAndSwap(false, true) {
		return nil
	}
	session.lease.Release()
	return nil
}

func (session *Session) discard() {
	if session == nil || session.lease == nil {
		return
	}
	session.lease.Invalidate()
	_ = session.Close()
}

func (session *Session) invoke(ctx context.Context, capability CapabilityID, payload any, accepted ...string) (Response, error) {
	if session == nil || session.lease == nil || session.released.Load() {
		return Response{}, ErrSessionReleased
	}
	descriptor, exists := Capability(capability)
	if !exists {
		return Response{}, &CapabilityError{Capability: capability, Reason: "not present in capability catalog"}
	}
	if err := session.client.checkSafety(descriptor, ""); err != nil {
		return Response{}, err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return Response{}, fmt.Errorf("encode %s request: %w", capability, err)
	}
	callContext, cancel, timeoutMS := session.client.callContext(ctx)
	defer cancel()
	session.client.installationMu.RLock()
	raw, err := session.lease.Invoke(callContext, nativeInvocation{Capability: capability, Export: descriptor.DLLExport, Payload: encoded, TimeoutMS: timeoutMS})
	session.client.installationMu.RUnlock()
	if err != nil {
		return Response{}, err
	}
	return parseResponse(capability, raw, accepted...)
}
