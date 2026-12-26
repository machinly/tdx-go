package tdx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/machinly/tdx-go/internal/driver"
	"github.com/machinly/tdx-go/internal/workerapp"
)

type poolHelperDriver struct {
	runID   int32
	handler driver.EventHandler
}

func (helper *poolHelperDriver) RunID() int32 { return helper.runID }
func (helper *poolHelperDriver) SetEventHandler(handler driver.EventHandler) {
	helper.handler = handler
}
func (helper *poolHelperDriver) Close() error { return nil }
func (helper *poolHelperDriver) Invoke(_ string, payload json.RawMessage, _ uint32) (json.RawMessage, error) {
	var request struct {
		Token   string `json:"token"`
		DelayMS int    `json:"delay_ms"`
		Crash   bool   `json:"crash"`
	}
	if err := json.Unmarshal(payload, &request); err != nil {
		return nil, err
	}
	if request.Crash {
		os.Exit(93)
	}
	if request.DelayMS > 0 {
		time.Sleep(time.Duration(request.DelayMS) * time.Millisecond)
	}
	return json.Marshal(map[string]any{"token": request.Token, "run_id": helper.runID})
}

var registrationPattern = regexp.MustCompile(`worker-(\d+)-generation-(\d+)\.go$`)

func TestPoolHelperProcess(t *testing.T) {
	if os.Getenv("TDX_GO_POOL_HELPER") != "1" {
		return
	}
	err := workerapp.Run(context.Background(), os.Stdin, os.Stdout, func(config driver.Config) (driver.Driver, error) {
		match := registrationPattern.FindStringSubmatch(filepath.Base(config.RegistrationPath))
		if len(match) != 3 {
			return nil, fmt.Errorf("bad registration %s", config.RegistrationPath)
		}
		slot, _ := strconv.Atoi(match[1])
		generation, _ := strconv.Atoi(match[2])
		return &poolHelperDriver{runID: int32((slot+1)*100000 + generation)}, nil
	})
	if err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func helperPoolConfig(t *testing.T) Config {
	t.Helper()
	config := DefaultConfig()
	config.DLLPath = "fake.dll"
	config.WorkerPath = os.Args[0]
	config.RegistrationDir = t.TempDir()
	config.PoolSize = 4
	config.MinReady = 4
	config.QueueLimit = 1
	config.DefaultTimeout = 5 * time.Second
	config.CallGracePeriod = 20 * time.Millisecond
	config.Restart.InitialBackoff = 5 * time.Millisecond
	config.Restart.MaxBackoff = 20 * time.Millisecond
	config.workerArgs = []string{"-test.run=TestPoolHelperProcess"}
	config.workerEnv = []string{"TDX_GO_POOL_HELPER=1"}
	return config
}

func TestOpenStartsFourIndependentWorkersAndRunsOverlappingCalls(t *testing.T) {
	client, err := Open(context.Background(), helperPoolConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := client.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	stats := client.Stats()
	if stats.Size != 4 || stats.Ready != 4 {
		t.Fatalf("stats=%#v", stats)
	}
	pids := map[int]bool{}
	runIDs := map[int32]bool{}
	for _, worker := range stats.Workers {
		pids[worker.PID] = true
		runIDs[worker.RunID] = true
	}
	if len(pids) != 4 || len(runIDs) != 4 {
		t.Fatalf("workers do not have distinct pid/run_id: %#v", stats.Workers)
	}

	pool := client.backend.(*processPool)
	leases := make([]nativeLease, 4)
	for index := range leases {
		leases[index], err = pool.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	var wait sync.WaitGroup
	errorsCh := make(chan error, 4)
	for index, lease := range leases {
		wait.Add(1)
		go func(index int, lease nativeLease) {
			defer wait.Done()
			defer lease.Release()
			token := fmt.Sprintf("call-%d", index)
			payload, _ := json.Marshal(map[string]any{"token": token, "delay_ms": 120})
			response, callErr := lease.Invoke(context.Background(), nativeInvocation{Capability: CapabilityStockInfo, Export: "echo", Payload: payload, TimeoutMS: 1000})
			if callErr != nil {
				errorsCh <- callErr
				return
			}
			var result struct {
				Token string `json:"token"`
				RunID int32  `json:"run_id"`
			}
			if json.Unmarshal(response, &result) != nil || result.Token != token || !runIDs[result.RunID] {
				errorsCh <- fmt.Errorf("cross-talk response %s", response)
			}
		}(index, lease)
	}
	wait.Wait()
	close(errorsCh)
	for callErr := range errorsCh {
		t.Fatal(callErr)
	}
	if elapsed := time.Since(start); elapsed > 350*time.Millisecond {
		t.Fatalf("four 120ms calls took %s; calls did not overlap", elapsed)
	}
}

func TestOneShotWorkerNeverReplacesCrashedProcess(t *testing.T) {
	cfg := helperPoolConfig(t)
	cfg.PoolSize, cfg.MinReady = 1, 1
	cfg.DisableWorkerRepair()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, e := Open(ctx, cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close(context.Background())
	pool := client.backend.(*processPool)
	if ready := client.Stats().Ready; ready != 1 {
		t.Fatal(ready)
	}
	lease, e := pool.Acquire(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = lease.Invoke(ctx, nativeInvocation{Capability: CapabilityStockInfo, Export: "echo", Payload: json.RawMessage(`{"crash":true}`), TimeoutMS: 1000}); e == nil {
		t.Fatal("expected injected fault")
	}
	lease.Release()
	pool.repairWG.Wait()
	stats := client.Stats()
	slot := pool.slots[0]
	slot.mu.RLock()
	defer slot.mu.RUnlock()
	if stats.Ready != 0 || slot.generation != 1 || slot.repairing || slot.worker != nil {
		t.Fatalf("unexpected replacement: %+v generation=%d", stats, slot.generation)
	}
	t.Log("injected exit 93, ready 1 -> 0, generation 1, no repair scheduled")
}

func TestPoolQueueBoundCrashIsolationGenerationFenceAndRepair(t *testing.T) {
	client, err := Open(context.Background(), helperPoolConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	pool := client.backend.(*processPool)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = client.Close(ctx)
	}()

	leases := make([]nativeLease, 4)
	for index := range leases {
		leases[index], err = pool.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
	}
	waiterCtx, waiterCancel := context.WithCancel(context.Background())
	waiterDone := make(chan error, 1)
	go func() {
		lease, acquireErr := pool.Acquire(waiterCtx)
		if lease != nil {
			lease.Release()
		}
		waiterDone <- acquireErr
	}()
	time.Sleep(20 * time.Millisecond)
	if _, err := pool.Acquire(context.Background()); !errors.Is(err, ErrPoolBusy) {
		t.Fatalf("queue overflow error=%v", err)
	}
	waiterCancel()
	if err := <-waiterDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("queued acquire error=%v", err)
	}

	crashed := leases[0]
	before := crashed.Metadata()
	crashPayload := json.RawMessage(`{"crash":true}`)
	if _, err := crashed.Invoke(context.Background(), nativeInvocation{Capability: CapabilityStockInfo, Export: "echo", Payload: crashPayload, TimeoutMS: 1000}); err == nil {
		t.Fatal("expected worker crash")
	}
	if _, err := crashed.Invoke(context.Background(), nativeInvocation{Capability: CapabilityStockInfo, Export: "echo", Payload: json.RawMessage(`{}`), TimeoutMS: 100}); !errors.Is(err, ErrWorkerLost) {
		t.Fatalf("old generation error=%v", err)
	}
	crashed.Release()

	// A different worker remains usable while the failed slot is replaced.
	response, err := leases[1].Invoke(context.Background(), nativeInvocation{Capability: CapabilityStockInfo, Export: "echo", Payload: json.RawMessage(`{"token":"survivor"}`), TimeoutMS: 1000})
	if err != nil || len(response) == 0 {
		t.Fatalf("surviving worker=%s,%v", response, err)
	}
	for _, lease := range leases[1:] {
		lease.Release()
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		stats := client.Stats()
		if stats.Ready == 4 {
			for _, worker := range stats.Workers {
				if worker.Slot == before.Slot {
					if worker.Generation <= before.Generation {
						t.Fatalf("generation did not advance: before=%#v after=%#v", before, worker)
					}
					if worker.RunID == before.RunID {
						t.Fatalf("run id did not change after repair")
					}
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("pool did not restore four workers: %#v", stats)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPoolRemovesOnlyItsRegistrationFilesOnClose(t *testing.T) {
	config := helperPoolConfig(t)
	keep := filepath.Join(config.RegistrationDir, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := Open(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("unrelated file was removed: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(config.RegistrationDir, "worker-*.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("registration files remain: %v", matches)
	}
}
