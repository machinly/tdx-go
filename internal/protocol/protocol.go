// Package protocol defines the private framed protocol between tdx.Client and
// tdx-worker. It is deliberately small and versioned so a worker can be
// replaced without exposing DLL details in the public package.
package protocol

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

const (
	Version      = 1
	MaxFrameSize = 16 << 20
)

type Kind string

const (
	KindConfigure Kind = "configure"
	KindReady     Kind = "ready"
	KindInvoke    Kind = "invoke"
	KindResponse  Kind = "response"
	KindEvent     Kind = "event"
	KindShutdown  Kind = "shutdown"
)

type Frame struct {
	Version   int          `json:"version"`
	Kind      Kind         `json:"kind"`
	ID        uint64       `json:"id,omitempty"`
	Configure *Configure   `json:"configure,omitempty"`
	Ready     *Ready       `json:"ready,omitempty"`
	Invoke    *Invoke      `json:"invoke,omitempty"`
	Response  *Response    `json:"response,omitempty"`
	Event     *Event       `json:"event,omitempty"`
	Error     *RemoteError `json:"error,omitempty"`
}

type Configure struct {
	DLLPath          string `json:"dll_path"`
	RegistrationPath string `json:"registration_path"`
	RunMode          int32  `json:"run_mode"`
	ABIPythonVersion int32  `json:"abi_python_version"`
}

type Ready struct {
	PID   int   `json:"pid"`
	RunID int32 `json:"run_id"`
}

type Invoke struct {
	Capability string          `json:"capability"`
	Export     string          `json:"export"`
	Payload    json.RawMessage `json:"payload"`
	TimeoutMS  uint32          `json:"timeout_ms"`
}

type Response struct {
	Payload json.RawMessage `json:"payload,omitempty"`
}

type Event struct {
	Payload json.RawMessage `json:"payload"`
}

type RemoteError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RemoteError) Error() string {
	if e == nil {
		return ""
	}
	if e.Code == "" {
		return e.Message
	}
	return e.Code + ": " + e.Message
}

// Encoder is safe for concurrent use. This matters because a DLL callback can
// emit an event while the worker is writing a normal response.
type Encoder struct {
	mu sync.Mutex
	w  io.Writer
}

func NewEncoder(writer io.Writer) *Encoder { return &Encoder{w: writer} }

func (encoder *Encoder) Encode(frame Frame) error {
	if frame.Version == 0 {
		frame.Version = Version
	}
	if err := validateFrame(frame); err != nil {
		return err
	}
	payload, err := json.Marshal(frame)
	if err != nil {
		return fmt.Errorf("encode frame JSON: %w", err)
	}
	if len(payload) > MaxFrameSize {
		return fmt.Errorf("frame is %d bytes: %w", len(payload), ErrFrameTooLarge)
	}

	encoder.mu.Lock()
	defer encoder.mu.Unlock()
	var prefix [4]byte
	binary.LittleEndian.PutUint32(prefix[:], uint32(len(payload)))
	if _, err := encoder.w.Write(prefix[:]); err != nil {
		return fmt.Errorf("write frame length: %w", err)
	}
	if _, err := encoder.w.Write(payload); err != nil {
		return fmt.Errorf("write frame payload: %w", err)
	}
	return nil
}

type Decoder struct{ r *bufio.Reader }

func NewDecoder(reader io.Reader) *Decoder { return &Decoder{r: bufio.NewReader(reader)} }

var (
	ErrFrameTooLarge = errors.New("protocol frame exceeds maximum size")
	ErrVersion       = errors.New("unsupported protocol version")
	ErrFrameKind     = errors.New("invalid protocol frame kind")
)

func (decoder *Decoder) Decode() (Frame, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(decoder.r, prefix[:]); err != nil {
		return Frame{}, err
	}
	size := binary.LittleEndian.Uint32(prefix[:])
	if size == 0 {
		return Frame{}, errors.New("empty protocol frame")
	}
	if size > MaxFrameSize {
		return Frame{}, fmt.Errorf("declared frame is %d bytes: %w", size, ErrFrameTooLarge)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(decoder.r, payload); err != nil {
		return Frame{}, fmt.Errorf("read frame payload: %w", err)
	}
	var frame Frame
	if err := json.Unmarshal(payload, &frame); err != nil {
		return Frame{}, fmt.Errorf("decode frame JSON: %w", err)
	}
	if err := validateFrame(frame); err != nil {
		return Frame{}, err
	}
	return frame, nil
}

func validateFrame(frame Frame) error {
	if frame.Version != Version {
		return fmt.Errorf("got protocol version %d, want %d: %w", frame.Version, Version, ErrVersion)
	}
	switch frame.Kind {
	case KindConfigure:
		if frame.Configure == nil {
			return errors.New("configure frame has no configuration")
		}
	case KindReady:
		if frame.Ready == nil {
			return errors.New("ready frame has no metadata")
		}
	case KindInvoke:
		if frame.ID == 0 || frame.Invoke == nil {
			return errors.New("invoke frame has no id or invocation")
		}
	case KindResponse:
		if frame.ID == 0 || (frame.Response == nil && frame.Error == nil) {
			return errors.New("response frame has no id or result")
		}
	case KindEvent:
		if frame.Event == nil {
			return errors.New("event frame has no event")
		}
	case KindShutdown:
		// No body.
	default:
		return fmt.Errorf("%q: %w", frame.Kind, ErrFrameKind)
	}
	return nil
}
