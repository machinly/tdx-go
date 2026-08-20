package tdx

import (
	"context"
	"encoding/json"
)

type nativeInvocation struct {
	Capability CapabilityID
	Export     string
	Payload    json.RawMessage
	TimeoutMS  uint32
}

type workerMetadata struct {
	Slot       int
	Generation uint64
	PID        int
	RunID      int32
}

type nativeLease interface {
	Invoke(context.Context, nativeInvocation) (json.RawMessage, error)
	Events() <-chan json.RawMessage
	Done() <-chan struct{}
	Err() error
	Metadata() workerMetadata
	Invalidate()
	Release()
}

type nativeBackend interface {
	Invoke(context.Context, nativeInvocation) (json.RawMessage, error)
	Acquire(context.Context) (nativeLease, error)
	Stats() PoolStats
	Close(context.Context) error
}
