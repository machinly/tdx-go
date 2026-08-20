package workerapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/machinly/tdx-go/internal/driver"
	"github.com/machinly/tdx-go/internal/protocol"
)

type fakeDriver struct {
	runID   int32
	handler driver.EventHandler
	closed  bool
	mu      sync.Mutex
}

func (fake *fakeDriver) RunID() int32                                { return fake.runID }
func (fake *fakeDriver) SetEventHandler(handler driver.EventHandler) { fake.handler = handler }
func (fake *fakeDriver) Invoke(export string, payload json.RawMessage, _ uint32) (json.RawMessage, error) {
	if export == "fail" {
		return nil, errors.New("native failure")
	}
	if fake.handler != nil {
		fake.handler(json.RawMessage(`{"Code":"000001.SZ"}`))
	}
	return append(json.RawMessage(nil), payload...), nil
}
func (fake *fakeDriver) Close() error {
	fake.mu.Lock()
	fake.closed = true
	fake.mu.Unlock()
	return nil
}

func TestRunConfiguresInvokesEmitsEventAndShutsDown(t *testing.T) {
	t.Parallel()
	var input bytes.Buffer
	inputEncoder := protocol.NewEncoder(&input)
	_ = inputEncoder.Encode(protocol.Frame{Kind: protocol.KindConfigure, Configure: &protocol.Configure{DLLPath: "x", RegistrationPath: "worker.go", RunMode: -1, ABIPythonVersion: 314}})
	_ = inputEncoder.Encode(protocol.Frame{Kind: protocol.KindInvoke, ID: 9, Invoke: &protocol.Invoke{Export: "echo", Payload: json.RawMessage(`{"type":2}`), TimeoutMS: 100}})
	_ = inputEncoder.Encode(protocol.Frame{Kind: protocol.KindShutdown})
	var output bytes.Buffer
	fake := &fakeDriver{runID: 42}
	err := Run(context.Background(), &input, &output, func(config driver.Config) (driver.Driver, error) {
		if config.RegistrationPath != "worker.go" {
			t.Fatalf("config = %#v", config)
		}
		return fake, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	decoder := protocol.NewDecoder(&output)
	ready, err := decoder.Decode()
	if err != nil || ready.Ready.RunID != 42 {
		t.Fatalf("ready = %#v, %v", ready, err)
	}
	event, err := decoder.Decode()
	if err != nil || event.Kind != protocol.KindEvent {
		t.Fatalf("event = %#v, %v", event, err)
	}
	response, err := decoder.Decode()
	if err != nil || response.ID != 9 || string(response.Response.Payload) != `{"type":2}` {
		t.Fatalf("response = %#v, %v", response, err)
	}
	if !fake.closed {
		t.Fatal("driver was not closed")
	}
}

func TestRunReturnsRemoteInitializationAndInvocationErrors(t *testing.T) {
	t.Parallel()
	configure := func() bytes.Buffer {
		var input bytes.Buffer
		_ = protocol.NewEncoder(&input).Encode(protocol.Frame{Kind: protocol.KindConfigure, Configure: &protocol.Configure{DLLPath: "x", RegistrationPath: "y"}})
		return input
	}
	input := configure()
	var output bytes.Buffer
	if err := Run(context.Background(), &input, &output, func(driver.Config) (driver.Driver, error) { return nil, errors.New("load") }); err == nil {
		t.Fatal("expected initialization failure")
	}
	ready, err := protocol.NewDecoder(&output).Decode()
	if err != nil || ready.Error == nil || ready.Error.Code != "initialize" {
		t.Fatalf("ready = %#v, %v", ready, err)
	}

	input = configure()
	_ = protocol.NewEncoder(&input).Encode(protocol.Frame{Kind: protocol.KindInvoke, ID: 3, Invoke: &protocol.Invoke{Export: "fail", Payload: json.RawMessage(`{}`), TimeoutMS: 1}})
	input.Write([]byte{})
	output.Reset()
	if err := Run(context.Background(), &input, &output, func(driver.Config) (driver.Driver, error) { return &fakeDriver{runID: 1}, nil }); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	decoder := protocol.NewDecoder(&output)
	_, _ = decoder.Decode()
	response, err := decoder.Decode()
	if err != nil || response.Error == nil || response.Error.Code != "driver" {
		t.Fatalf("response = %#v, %v", response, err)
	}
}
