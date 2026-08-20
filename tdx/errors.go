package tdx

import (
	"errors"
	"fmt"
)

var (
	ErrClosed                = errors.New("tdx client is closed")
	ErrPoolBusy              = errors.New("tdx worker pool queue is full")
	ErrNoWorker              = errors.New("no TDX worker is ready")
	ErrSessionReleased       = errors.New("tdx session has been released")
	ErrCapabilityDisabled    = errors.New("tdx capability is disabled by safety policy")
	ErrCapabilityUnavailable = errors.New("tdx capability is unavailable for this vendor runtime")
	ErrWorkerLost            = errors.New("tdx worker process was lost")
	ErrProtocol              = errors.New("tdx worker protocol error")
)

type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return "invalid TDX request: " + e.Message
	}
	return fmt.Sprintf("invalid TDX request field %s: %s", e.Field, e.Message)
}

type VendorError struct {
	Operation CapabilityID
	ErrorID   string
	Message   string
	Raw       []byte
}

func (e *VendorError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("TDX %s returned ErrorId=%s", e.Operation, e.ErrorID)
	}
	return fmt.Sprintf("TDX %s returned ErrorId=%s: %s", e.Operation, e.ErrorID, e.Message)
}

func (e *VendorError) ConnectionLost() bool {
	return e.ErrorID == "6" || e.ErrorID == "7"
}

type CapabilityError struct {
	Capability CapabilityID
	Reason     string
	Disabled   bool
}

func (e *CapabilityError) Error() string {
	if e.Disabled {
		return fmt.Sprintf("%s: %v (%s)", e.Capability, ErrCapabilityDisabled, e.Reason)
	}
	return fmt.Sprintf("%s: %v (%s)", e.Capability, ErrCapabilityUnavailable, e.Reason)
}

func (e *CapabilityError) Unwrap() error {
	if e.Disabled {
		return ErrCapabilityDisabled
	}
	return ErrCapabilityUnavailable
}

type WorkerError struct {
	Slot       int
	Generation uint64
	Cause      error
}

func (e *WorkerError) Error() string {
	return fmt.Sprintf("TDX worker slot %d generation %d: %v", e.Slot, e.Generation, e.Cause)
}

func (e *WorkerError) Unwrap() error {
	if e.Cause == nil {
		return ErrWorkerLost
	}
	return e.Cause
}
