//go:build windows && amd64

package driver

import (
	"encoding/json"
	"testing"
)

func TestRealtimeSubscribeDetection(t *testing.T) {
	t.Parallel()
	if !isRealtimeSubscribe(json.RawMessage(`{"type":102,"sub_type":0}`)) {
		t.Fatal("subscribe request was not detected")
	}
	for _, payload := range []string{`{"type":102,"sub_type":1}`, `{"type":3}`, `not-json`} {
		if isRealtimeSubscribe(json.RawMessage(payload)) {
			t.Fatalf("non-subscribe request was detected: %s", payload)
		}
	}
}
