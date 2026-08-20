package protocol

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
)

func TestRoundTripEveryFrameKind(t *testing.T) {
	t.Parallel()
	frames := []Frame{
		{Kind: KindConfigure, Configure: &Configure{DLLPath: `C:\tdx.dll`, RegistrationPath: `C:\worker-1.go`, RunMode: -1, ABIPythonVersion: 314}},
		{Kind: KindReady, Ready: &Ready{PID: 123, RunID: 7}},
		{Kind: KindInvoke, ID: 1, Invoke: &Invoke{Capability: "get_stock_info", Export: "GetTdxDataStr", Payload: json.RawMessage(`{"type":2}`), TimeoutMS: 5000}},
		{Kind: KindResponse, ID: 1, Response: &Response{Payload: json.RawMessage(`{"ErrorId":"0"}`)}},
		{Kind: KindResponse, ID: 2, Error: &RemoteError{Code: "native", Message: "boom"}},
		{Kind: KindEvent, Event: &Event{Payload: json.RawMessage(`{"code":"000001.SZ"}`)}},
		{Kind: KindShutdown},
	}
	var stream bytes.Buffer
	encoder := NewEncoder(&stream)
	for _, frame := range frames {
		if err := encoder.Encode(frame); err != nil {
			t.Fatalf("Encode(%s): %v", frame.Kind, err)
		}
	}
	decoder := NewDecoder(&stream)
	for index, want := range frames {
		got, err := decoder.Decode()
		if err != nil {
			t.Fatalf("Decode(%d): %v", index, err)
		}
		if got.Kind != want.Kind || got.ID != want.ID || got.Version != Version {
			t.Fatalf("frame %d = %#v, want kind=%s id=%d version=%d", index, got, want.Kind, want.ID, Version)
		}
	}
}

func TestDecoderRejectsOversizedAndTruncatedFrames(t *testing.T) {
	t.Parallel()
	var oversized bytes.Buffer
	_ = binary.Write(&oversized, binary.LittleEndian, uint32(MaxFrameSize+1))
	if _, err := NewDecoder(&oversized).Decode(); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversized error = %v", err)
	}

	var truncated bytes.Buffer
	_ = binary.Write(&truncated, binary.LittleEndian, uint32(10))
	truncated.WriteString("{}")
	if _, err := NewDecoder(&truncated).Decode(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated error = %v", err)
	}
}

func TestEncoderSerializesConcurrentFrames(t *testing.T) {
	t.Parallel()
	var stream bytes.Buffer
	encoder := NewEncoder(&stream)
	const count = 64
	var wait sync.WaitGroup
	for index := 1; index <= count; index++ {
		wait.Add(1)
		go func(id uint64) {
			defer wait.Done()
			if err := encoder.Encode(Frame{Kind: KindResponse, ID: id, Response: &Response{Payload: json.RawMessage(`{}`)}}); err != nil {
				t.Errorf("Encode(%d): %v", id, err)
			}
		}(uint64(index))
	}
	wait.Wait()
	decoder := NewDecoder(&stream)
	seen := make(map[uint64]bool, count)
	for range count {
		frame, err := decoder.Decode()
		if err != nil {
			t.Fatal(err)
		}
		seen[frame.ID] = true
	}
	if len(seen) != count {
		t.Fatalf("decoded %d unique frames, want %d", len(seen), count)
	}
}
