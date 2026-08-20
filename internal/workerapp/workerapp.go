// Package workerapp runs one isolated TPythClient connection over the private
// stdin/stdout protocol. A process hosts exactly one Driver and executes one
// native call at a time.
package workerapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/machinly/tdx-go/internal/driver"
	"github.com/machinly/tdx-go/internal/protocol"
)

func Run(ctx context.Context, input io.Reader, output io.Writer, open driver.OpenFunc) error {
	if open == nil {
		open = driver.Open
	}
	decoder := protocol.NewDecoder(input)
	encoder := protocol.NewEncoder(output)

	first, err := decoder.Decode()
	if err != nil {
		return fmt.Errorf("read worker configuration: %w", err)
	}
	if first.Kind != protocol.KindConfigure || first.Configure == nil {
		return errors.New("first worker frame must be configure")
	}
	configuration := first.Configure
	native, err := open(driver.Config{
		DLLPath:          configuration.DLLPath,
		RegistrationPath: configuration.RegistrationPath,
		RunMode:          configuration.RunMode,
		ABIPythonVersion: configuration.ABIPythonVersion,
	})
	if err != nil {
		_ = encoder.Encode(protocol.Frame{Kind: protocol.KindReady, Ready: &protocol.Ready{PID: os.Getpid(), RunID: -1}, Error: &protocol.RemoteError{Code: "initialize", Message: err.Error()}})
		return err
	}
	defer native.Close()
	native.SetEventHandler(func(payload json.RawMessage) {
		_ = encoder.Encode(protocol.Frame{Kind: protocol.KindEvent, Event: &protocol.Event{Payload: payload}})
	})
	if err := encoder.Encode(protocol.Frame{Kind: protocol.KindReady, Ready: &protocol.Ready{PID: os.Getpid(), RunID: native.RunID()}}); err != nil {
		return fmt.Errorf("send worker ready: %w", err)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		frame, err := decoder.Decode()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read worker frame: %w", err)
		}
		switch frame.Kind {
		case protocol.KindShutdown:
			return nil
		case protocol.KindInvoke:
			invocation := frame.Invoke
			response, invokeErr := native.Invoke(invocation.Export, invocation.Payload, invocation.TimeoutMS)
			result := protocol.Frame{Kind: protocol.KindResponse, ID: frame.ID}
			if invokeErr != nil {
				result.Error = &protocol.RemoteError{Code: "driver", Message: invokeErr.Error()}
			} else {
				result.Response = &protocol.Response{Payload: response}
			}
			if err := encoder.Encode(result); err != nil {
				return fmt.Errorf("send worker response: %w", err)
			}
		default:
			return fmt.Errorf("unexpected worker frame %q", frame.Kind)
		}
	}
}
