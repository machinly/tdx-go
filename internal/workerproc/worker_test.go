package workerproc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/machinly/tdx-go/internal/driver"
	"github.com/machinly/tdx-go/internal/workerapp"
)

type helperDriver struct {
	runID   int32
	handler driver.EventHandler
}

func (helper *helperDriver) RunID() int32                                { return helper.runID }
func (helper *helperDriver) SetEventHandler(handler driver.EventHandler) { helper.handler = handler }
func (helper *helperDriver) Close() error                                { return nil }
func (helper *helperDriver) Invoke(_ string, payload json.RawMessage, _ uint32) (json.RawMessage, error) {
	var request struct {
		DelayMS int  `json:"delay_ms"`
		Crash   bool `json:"crash"`
		Fail    bool `json:"fail"`
		Event   bool `json:"event"`
	}
	_ = json.Unmarshal(payload, &request)
	if request.Crash {
		os.Exit(91)
	}
	if request.DelayMS > 0 {
		time.Sleep(time.Duration(request.DelayMS) * time.Millisecond)
	}
	if request.Fail {
		return nil, errors.New("requested failure")
	}
	if request.Event && helper.handler != nil {
		helper.handler(json.RawMessage(`{"Code":"000001.SZ"}`))
	}
	return payload, nil
}

func TestWorkerHelperProcess(t *testing.T) {
	if os.Getenv("TDX_GO_HELPER_WORKER") != "1" {
		return
	}
	runID, _ := strconv.Atoi(os.Getenv("TDX_GO_HELPER_RUN_ID"))
	err := workerapp.Run(context.Background(), os.Stdin, os.Stdout, func(driver.Config) (driver.Driver, error) {
		return &helperDriver{runID: int32(runID)}, nil
	})
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func startHelper(t *testing.T, runID int, grace time.Duration) *Worker {
	t.Helper()
	worker, err := Start(context.Background(), Config{
		Executable: os.Args[0],
		Args:       []string{"-test.run=TestWorkerHelperProcess"},
		Env:        []string{"TDX_GO_HELPER_WORKER=1", "TDX_GO_HELPER_RUN_ID=" + strconv.Itoa(runID)},
		DLLPath:    "fake.dll", RegistrationPath: "worker.go", RunMode: -1,
		ABIPythonVersion: 314, Slot: 2, Generation: 3,
		StartTimeout: 5 * time.Second, CallGracePeriod: grace,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		context, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = worker.Close(context)
	})
	return worker
}

func TestWorkerInvokeEventMetadataAndRemoteError(t *testing.T) {
	worker := startHelper(t, 37, 50*time.Millisecond)
	if worker.RunID() != 37 || worker.Slot() != 2 || worker.Generation() != 3 || worker.PID() <= 0 {
		t.Fatalf("metadata run=%d slot=%d generation=%d pid=%d", worker.RunID(), worker.Slot(), worker.Generation(), worker.PID())
	}
	payload := json.RawMessage(`{"event":true}`)
	got, err := worker.Invoke(context.Background(), Invocation{Export: "echo", Payload: payload, TimeoutMS: 100})
	if err != nil || string(got) != string(payload) {
		t.Fatalf("Invoke = %s, %v", got, err)
	}
	select {
	case event := <-worker.Events():
		if string(event) != `{"Code":"000001.SZ"}` {
			t.Fatalf("event=%s", event)
		}
	case <-time.After(time.Second):
		t.Fatal("no event")
	}
	_, err = worker.Invoke(context.Background(), Invocation{Export: "echo", Payload: json.RawMessage(`{"fail":true}`), TimeoutMS: 100})
	var remote interface{ Error() string }
	if err == nil || !errors.As(err, &remote) {
		t.Fatalf("remote error = %v", err)
	}
}

func TestWorkerKillsHungProcessAfterCancellationGrace(t *testing.T) {
	worker := startHelper(t, 38, 20*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := worker.Invoke(ctx, Invocation{Export: "echo", Payload: json.RawMessage(`{"delay_ms":500}`), TimeoutMS: 1000})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Invoke error = %v", err)
	}
	select {
	case <-worker.Done():
	case <-time.After(time.Second):
		t.Fatal("worker was not killed")
	}
}

func TestWorkerDetectsCrash(t *testing.T) {
	worker := startHelper(t, 39, 10*time.Millisecond)
	_, err := worker.Invoke(context.Background(), Invocation{Export: "echo", Payload: json.RawMessage(`{"crash":true}`), TimeoutMS: 100})
	if err == nil {
		t.Fatal("expected process loss")
	}
	if worker.Alive() {
		t.Fatal("crashed worker reports alive")
	}
}
