// Package workerproc owns child tdx-worker processes. A Worker is deliberately
// single-flight: parallelism comes from the parent pool, not concurrent calls
// into one DLL session.
package workerproc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/machinly/tdx-go/internal/protocol"
)

type Config struct {
	Executable       string
	Args             []string
	Env              []string
	DLLPath          string
	RegistrationPath string
	RunMode          int32
	ABIPythonVersion int32
	Slot             int
	Generation       uint64
	StartTimeout     time.Duration
	CallGracePeriod  time.Duration
}

type Invocation struct {
	Capability string
	Export     string
	Payload    json.RawMessage
	TimeoutMS  uint32
}

type responseResult struct {
	id      uint64
	payload json.RawMessage
	remote  *protocol.RemoteError
}

type readyResult struct {
	ready  *protocol.Ready
	remote *protocol.RemoteError
}

type Worker struct {
	config Config
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	encode *protocol.Encoder

	callMu  sync.Mutex
	closeMu sync.Mutex
	nextID  atomic.Uint64
	closing atomic.Bool

	readyCh    chan readyResult
	responseCh chan responseResult
	events     chan json.RawMessage
	done       chan struct{}
	deadOnce   sync.Once
	deathMu    sync.RWMutex
	deathErr   error
	stderr     *lockedBuffer

	runID int32
	pid   int
}

func Start(ctx context.Context, config Config) (*Worker, error) {
	if config.Executable == "" {
		return nil, errors.New("worker executable is required")
	}
	if config.DLLPath == "" || config.RegistrationPath == "" {
		return nil, errors.New("worker DLL and registration paths are required")
	}
	if config.StartTimeout <= 0 {
		config.StartTimeout = 15 * time.Second
	}
	if config.CallGracePeriod < 0 {
		return nil, errors.New("worker call grace period cannot be negative")
	}
	command := exec.Command(config.Executable, config.Args...)
	if config.Env != nil {
		command.Env = append(os.Environ(), config.Env...)
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open worker stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open worker stdout: %w", err)
	}
	stderr := &lockedBuffer{limit: 32 << 10}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start worker: %w", err)
	}
	worker := &Worker{
		config:     config,
		cmd:        command,
		stdin:      stdin,
		encode:     protocol.NewEncoder(stdin),
		readyCh:    make(chan readyResult, 1),
		responseCh: make(chan responseResult, 1),
		events:     make(chan json.RawMessage, 1024),
		done:       make(chan struct{}),
		stderr:     stderr,
	}
	go worker.readLoop(stdout)
	go func() {
		err := command.Wait()
		if err == nil && !worker.closing.Load() {
			err = errors.New("worker exited unexpectedly")
		}
		worker.markDead(worker.withStderr(err))
	}()
	configure := protocol.Frame{Kind: protocol.KindConfigure, Configure: &protocol.Configure{
		DLLPath: config.DLLPath, RegistrationPath: config.RegistrationPath,
		RunMode: config.RunMode, ABIPythonVersion: config.ABIPythonVersion,
	}}
	if err := worker.encode.Encode(configure); err != nil {
		worker.kill()
		return nil, fmt.Errorf("configure worker: %w", err)
	}
	timer := time.NewTimer(config.StartTimeout)
	defer timer.Stop()
	select {
	case ready := <-worker.readyCh:
		if ready.remote != nil {
			worker.kill()
			return nil, fmt.Errorf("worker initialization: %w", ready.remote)
		}
		if ready.ready == nil || ready.ready.RunID < 0 {
			worker.kill()
			return nil, errors.New("worker returned invalid ready metadata")
		}
		worker.runID = ready.ready.RunID
		worker.pid = ready.ready.PID
		return worker, nil
	case <-ctx.Done():
		worker.kill()
		return nil, ctx.Err()
	case <-timer.C:
		worker.kill()
		return nil, errors.New("worker initialization timed out")
	case <-worker.done:
		return nil, worker.DeathError()
	}
}

func (worker *Worker) Invoke(ctx context.Context, invocation Invocation) (json.RawMessage, error) {
	worker.callMu.Lock()
	defer worker.callMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-worker.done:
		return nil, worker.DeathError()
	default:
	}
	id := worker.nextID.Add(1)
	frame := protocol.Frame{Kind: protocol.KindInvoke, ID: id, Invoke: &protocol.Invoke{
		Capability: invocation.Capability,
		Export:     invocation.Export,
		Payload:    invocation.Payload,
		TimeoutMS:  invocation.TimeoutMS,
	}}
	if err := worker.encode.Encode(frame); err != nil {
		worker.kill()
		return nil, fmt.Errorf("send invocation to worker: %w", err)
	}
	select {
	case response := <-worker.responseCh:
		return worker.finishResponse(id, response)
	case <-worker.done:
		return nil, worker.DeathError()
	case <-ctx.Done():
		return worker.finishCancelled(ctx, id)
	}
}

func (worker *Worker) finishCancelled(ctx context.Context, id uint64) (json.RawMessage, error) {
	if worker.config.CallGracePeriod == 0 {
		worker.kill()
		return nil, ctx.Err()
	}
	timer := time.NewTimer(worker.config.CallGracePeriod)
	defer timer.Stop()
	select {
	case response := <-worker.responseCh:
		if response.id != id {
			worker.kill()
			return nil, fmt.Errorf("cancelled call received response id %d, want %d", response.id, id)
		}
		return nil, ctx.Err()
	case <-worker.done:
		return nil, ctx.Err()
	case <-timer.C:
		worker.kill()
		return nil, ctx.Err()
	}
}

func (worker *Worker) finishResponse(id uint64, response responseResult) (json.RawMessage, error) {
	if response.id != id {
		worker.kill()
		return nil, fmt.Errorf("worker response id %d does not match invocation %d", response.id, id)
	}
	if response.remote != nil {
		return nil, response.remote
	}
	return response.payload, nil
}

func (worker *Worker) readLoop(stdout io.Reader) {
	decoder := protocol.NewDecoder(stdout)
	for {
		frame, err := decoder.Decode()
		if err != nil {
			worker.markDead(worker.withStderr(err))
			return
		}
		switch frame.Kind {
		case protocol.KindReady:
			select {
			case worker.readyCh <- readyResult{ready: frame.Ready, remote: frame.Error}:
			default:
				worker.markDead(errors.New("duplicate ready frame"))
				return
			}
		case protocol.KindResponse:
			result := responseResult{id: frame.ID, remote: frame.Error}
			if frame.Response != nil {
				result.payload = append(json.RawMessage(nil), frame.Response.Payload...)
			}
			select {
			case worker.responseCh <- result:
			case <-worker.done:
				return
			}
		case protocol.KindEvent:
			payload := append(json.RawMessage(nil), frame.Event.Payload...)
			select {
			case worker.events <- payload:
			default:
			}
		default:
			worker.markDead(fmt.Errorf("unexpected frame from worker: %s", frame.Kind))
			worker.kill()
			return
		}
	}
}

func (worker *Worker) RunID() int32                   { return worker.runID }
func (worker *Worker) PID() int                       { return worker.pid }
func (worker *Worker) Slot() int                      { return worker.config.Slot }
func (worker *Worker) Generation() uint64             { return worker.config.Generation }
func (worker *Worker) Events() <-chan json.RawMessage { return worker.events }
func (worker *Worker) Done() <-chan struct{}          { return worker.done }

func (worker *Worker) Alive() bool {
	select {
	case <-worker.done:
		return false
	default:
		return true
	}
}

func (worker *Worker) DeathError() error {
	worker.deathMu.RLock()
	defer worker.deathMu.RUnlock()
	if worker.deathErr == nil {
		return errors.New("worker process is unavailable")
	}
	return worker.deathErr
}

func (worker *Worker) Close(ctx context.Context) error {
	worker.closeMu.Lock()
	defer worker.closeMu.Unlock()
	if !worker.closing.CompareAndSwap(false, true) {
		select {
		case <-worker.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	_ = worker.encode.Encode(protocol.Frame{Kind: protocol.KindShutdown})
	_ = worker.stdin.Close()
	select {
	case <-worker.done:
		return nil
	case <-ctx.Done():
		worker.kill()
		return ctx.Err()
	}
}

func (worker *Worker) Kill() { worker.kill() }

func (worker *Worker) kill() {
	if worker.cmd != nil && worker.cmd.Process != nil {
		_ = worker.cmd.Process.Kill()
	}
}

func (worker *Worker) markDead(err error) {
	worker.deadOnce.Do(func() {
		worker.deathMu.Lock()
		worker.deathErr = err
		worker.deathMu.Unlock()
		close(worker.done)
	})
}

func (worker *Worker) withStderr(err error) error {
	if err == nil {
		return nil
	}
	stderr := strings.TrimSpace(worker.stderr.String())
	if stderr == "" {
		return err
	}
	return fmt.Errorf("%w (stderr: %s)", err, stderr)
}

type lockedBuffer struct {
	mu    sync.Mutex
	data  []byte
	limit int
}

func (buffer *lockedBuffer) Write(payload []byte) (int, error) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	original := len(payload)
	remaining := buffer.limit - len(buffer.data)
	if remaining > 0 {
		if len(payload) > remaining {
			payload = payload[:remaining]
		}
		buffer.data = append(buffer.data, payload...)
	}
	return original, nil
}

func (buffer *lockedBuffer) String() string {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return string(buffer.data)
}
