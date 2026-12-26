package tdx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/machinly/tdx-go/internal/workerproc"
)

type WorkerStatus struct {
	Slot       int
	Generation uint64
	PID        int
	RunID      int32
	Ready      bool
	Leased     bool
}

type PoolStats struct {
	Size    int
	Ready   int
	Leased  int
	Workers []WorkerStatus
}

type poolSlot struct {
	mu         sync.RWMutex
	index      int
	generation uint64
	worker     *workerproc.Worker
	leased     bool
	repairing  bool
	files      []string
}

type processPool struct {
	config Config
	slots  []*poolSlot

	available            chan *poolSlot
	admission            chan struct{}
	done                 chan struct{}
	closed               atomic.Bool
	closeOnce            sync.Once
	ownedRegistrationDir bool
	repairWG             sync.WaitGroup

	// workerArgs/workerEnv are intentionally private test seams. Production
	// always starts the standalone tdx-worker with no extra arguments.
	workerArgs []string
	workerEnv  []string
}

func newProcessPool(ctx context.Context, config Config) (*processPool, error) {
	ownedDir := false
	if config.RegistrationDir == "" {
		directory, err := os.MkdirTemp("", "tdx-go-registrations-")
		if err != nil {
			return nil, fmt.Errorf("create worker registration directory: %w", err)
		}
		config.RegistrationDir = directory
		ownedDir = true
	} else if err := os.MkdirAll(config.RegistrationDir, 0o700); err != nil {
		return nil, fmt.Errorf("create worker registration directory: %w", err)
	}
	pool := &processPool{
		config:               config,
		available:            make(chan *poolSlot, config.PoolSize),
		admission:            make(chan struct{}, config.PoolSize+config.QueueLimit),
		done:                 make(chan struct{}),
		ownedRegistrationDir: ownedDir,
		workerArgs:           append([]string(nil), config.workerArgs...),
		workerEnv:            append([]string(nil), config.workerEnv...),
	}
	pool.slots = make([]*poolSlot, config.PoolSize)
	type started struct {
		slot *poolSlot
		err  error
	}
	results := make(chan started, config.PoolSize)
	for index := range config.PoolSize {
		slot := &poolSlot{index: index}
		pool.slots[index] = slot
		go func() {
			err := pool.startSlot(ctx, slot)
			results <- started{slot: slot, err: err}
		}()
	}
	ready := 0
	var failures []error
	for range config.PoolSize {
		result := <-results
		if result.err != nil {
			failures = append(failures, fmt.Errorf("slot %d: %w", result.slot.index, result.err))
			continue
		}
		ready++
		pool.available <- result.slot
	}
	if ready < config.MinReady {
		close(pool.done)
		closeContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, slot := range pool.slots {
			slot.mu.RLock()
			worker := slot.worker
			slot.mu.RUnlock()
			if worker != nil {
				_ = worker.Close(closeContext)
			}
		}
		pool.cleanupRegistrationFiles()
		return nil, fmt.Errorf("only %d/%d TDX workers ready (minimum %d): %w", ready, config.PoolSize, config.MinReady, errors.Join(failures...))
	}
	for _, slot := range pool.slots {
		slot.mu.RLock()
		missing := slot.worker == nil
		slot.mu.RUnlock()
		if missing {
			pool.scheduleRepair(slot)
		}
	}
	return pool, nil
}

func (pool *processPool) startSlot(ctx context.Context, slot *poolSlot) error {
	slot.mu.Lock()
	slot.generation++
	generation := slot.generation
	slot.mu.Unlock()
	registrationPath := filepath.Join(pool.config.RegistrationDir, fmt.Sprintf("worker-%02d-generation-%06d.go", slot.index, generation))
	marker := []byte(fmt.Sprintf("// tdx-go worker registration\n// slot=%d generation=%d\n", slot.index, generation))
	if err := os.WriteFile(registrationPath, marker, 0o600); err != nil {
		return fmt.Errorf("create registration file: %w", err)
	}
	slot.mu.Lock()
	slot.files = append(slot.files, registrationPath)
	slot.mu.Unlock()
	worker, err := workerproc.Start(ctx, workerproc.Config{
		Executable:       pool.config.WorkerPath,
		Args:             pool.workerArgs,
		Env:              pool.workerEnv,
		DLLPath:          pool.config.DLLPath,
		RegistrationPath: registrationPath,
		RunMode:          pool.config.RunMode,
		ABIPythonVersion: pool.config.ABIPythonVersion,
		Slot:             slot.index,
		Generation:       generation,
		StartTimeout:     minDuration(pool.config.DefaultTimeout, 30*time.Second),
		CallGracePeriod:  pool.config.CallGracePeriod,
	})
	if err != nil {
		return err
	}
	slot.mu.Lock()
	if pool.closed.Load() || slot.generation != generation {
		slot.mu.Unlock()
		closeContext, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = worker.Close(closeContext)
		return ErrClosed
	}
	slot.worker = worker
	slot.mu.Unlock()
	return nil
}

func (pool *processPool) Invoke(ctx context.Context, invocation nativeInvocation) (json.RawMessage, error) {
	lease, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer lease.Release()
	return lease.Invoke(ctx, invocation)
}

func (pool *processPool) Acquire(ctx context.Context) (nativeLease, error) {
	if pool.closed.Load() {
		return nil, ErrClosed
	}
	select {
	case pool.admission <- struct{}{}:
	default:
		return nil, ErrPoolBusy
	}
	releaseAdmission := true
	defer func() {
		if releaseAdmission {
			<-pool.admission
		}
	}()
	for {
		select {
		case <-pool.done:
			return nil, ErrClosed
		case <-ctx.Done():
			return nil, ctx.Err()
		case slot := <-pool.available:
			slot.mu.Lock()
			worker := slot.worker
			if worker == nil || !worker.Alive() {
				slot.worker = nil
				slot.mu.Unlock()
				pool.scheduleRepair(slot)
				continue
			}
			slot.leased = true
			lease := &poolLease{pool: pool, slot: slot, worker: worker, generation: slot.generation}
			slot.mu.Unlock()
			releaseAdmission = false
			return lease, nil
		}
	}
}

type poolLease struct {
	pool       *processPool
	slot       *poolSlot
	worker     *workerproc.Worker
	generation uint64
	released   atomic.Bool
}

func (lease *poolLease) Invoke(ctx context.Context, invocation nativeInvocation) (json.RawMessage, error) {
	if lease.released.Load() {
		return nil, ErrSessionReleased
	}
	lease.slot.mu.RLock()
	valid := lease.slot.generation == lease.generation && lease.slot.worker == lease.worker
	lease.slot.mu.RUnlock()
	if !valid || !lease.worker.Alive() {
		return nil, &WorkerError{Slot: lease.slot.index, Generation: lease.generation, Cause: ErrWorkerLost}
	}
	response, err := lease.worker.Invoke(ctx, workerproc.Invocation{
		Capability: string(invocation.Capability), Export: invocation.Export,
		Payload: invocation.Payload, TimeoutMS: invocation.TimeoutMS,
	})
	if err != nil {
		if !lease.worker.Alive() {
			err = errors.Join(ErrWorkerLost, err)
		}
		return nil, &WorkerError{Slot: lease.slot.index, Generation: lease.generation, Cause: err}
	}
	return response, nil
}

func (lease *poolLease) Events() <-chan json.RawMessage { return lease.worker.Events() }
func (lease *poolLease) Done() <-chan struct{}          { return lease.worker.Done() }
func (lease *poolLease) Err() error {
	lease.slot.mu.RLock()
	valid := lease.slot.generation == lease.generation && lease.slot.worker == lease.worker
	lease.slot.mu.RUnlock()
	if valid && lease.worker.Alive() {
		return nil
	}
	return &WorkerError{Slot: lease.slot.index, Generation: lease.generation, Cause: errors.Join(ErrWorkerLost, lease.worker.DeathError())}
}
func (lease *poolLease) Metadata() workerMetadata {
	return workerMetadata{Slot: lease.slot.index, Generation: lease.generation, PID: lease.worker.PID(), RunID: lease.worker.RunID()}
}
func (lease *poolLease) Invalidate() {
	if lease == nil || lease.worker == nil {
		return
	}
	lease.worker.Kill()
}
func (lease *poolLease) Release() {
	if !lease.released.CompareAndSwap(false, true) {
		return
	}
	slot := lease.slot
	slot.mu.Lock()
	slot.leased = false
	alive := slot.generation == lease.generation && slot.worker == lease.worker && lease.worker.Alive()
	if !alive && slot.worker == lease.worker {
		slot.worker = nil
	}
	slot.mu.Unlock()
	<-lease.pool.admission
	if lease.pool.closed.Load() {
		return
	}
	if alive {
		select {
		case lease.pool.available <- slot:
		case <-lease.pool.done:
		}
	} else {
		lease.pool.scheduleRepair(slot)
	}
}

func (pool *processPool) scheduleRepair(slot *poolSlot) {
	if pool.config.disableRepair {
		return
	}
	slot.mu.Lock()
	if slot.repairing || pool.closed.Load() {
		slot.mu.Unlock()
		return
	}
	slot.repairing = true
	slot.mu.Unlock()
	pool.repairWG.Add(1)
	go func() {
		defer pool.repairWG.Done()
		defer func() { slot.mu.Lock(); slot.repairing = false; slot.mu.Unlock() }()
		backoff := pool.config.Restart.InitialBackoff
		attempts := 0
		for !pool.closed.Load() {
			attempts++
			startContext, cancel := context.WithTimeout(context.Background(), minDuration(pool.config.DefaultTimeout, 30*time.Second))
			err := pool.startSlot(startContext, slot)
			cancel()
			if err == nil {
				select {
				case pool.available <- slot:
				case <-pool.done:
				}
				return
			}
			pool.config.Logger.Warn("TDX worker restart failed", "slot", slot.index, "attempt", attempts, "error", err)
			if pool.config.Restart.MaxAttempts > 0 && attempts >= pool.config.Restart.MaxAttempts {
				return
			}
			if backoff > 0 {
				timer := time.NewTimer(backoff)
				select {
				case <-timer.C:
				case <-pool.done:
					timer.Stop()
					return
				}
			}
			if backoff == 0 {
				backoff = time.Millisecond
			}
			backoff *= 2
			if maximum := pool.config.Restart.MaxBackoff; maximum > 0 && backoff > maximum {
				backoff = maximum
			}
		}
	}()
}

func (pool *processPool) Stats() PoolStats {
	stats := PoolStats{Size: len(pool.slots), Workers: make([]WorkerStatus, 0, len(pool.slots))}
	for _, slot := range pool.slots {
		slot.mu.RLock()
		status := WorkerStatus{Slot: slot.index, Generation: slot.generation, Leased: slot.leased}
		if slot.worker != nil {
			status.PID = slot.worker.PID()
			status.RunID = slot.worker.RunID()
			status.Ready = slot.worker.Alive()
		}
		slot.mu.RUnlock()
		if status.Ready {
			stats.Ready++
		}
		if status.Leased {
			stats.Leased++
		}
		stats.Workers = append(stats.Workers, status)
	}
	return stats
}

func (pool *processPool) Close(ctx context.Context) error {
	var result error
	pool.closeOnce.Do(func() {
		pool.closed.Store(true)
		close(pool.done)
		var wait sync.WaitGroup
		errorsCh := make(chan error, len(pool.slots))
		for _, slot := range pool.slots {
			slot.mu.RLock()
			worker := slot.worker
			slot.mu.RUnlock()
			if worker == nil {
				continue
			}
			wait.Add(1)
			go func() {
				defer wait.Done()
				if err := worker.Close(ctx); err != nil {
					errorsCh <- err
				}
			}()
		}
		wait.Wait()
		close(errorsCh)
		var closeErrors []error
		for err := range errorsCh {
			closeErrors = append(closeErrors, err)
		}
		result = errors.Join(closeErrors...)
		pool.repairWG.Wait()
		pool.cleanupRegistrationFiles()
	})
	return result
}

func (pool *processPool) cleanupRegistrationFiles() {
	if pool.ownedRegistrationDir {
		_ = os.RemoveAll(pool.config.RegistrationDir)
		return
	}
	for _, slot := range pool.slots {
		slot.mu.RLock()
		files := append([]string(nil), slot.files...)
		slot.mu.RUnlock()
		for _, file := range files {
			_ = os.Remove(file)
		}
	}
}

func minDuration(left, right time.Duration) time.Duration {
	if left <= 0 {
		return right
	}
	if right <= 0 || left < right {
		return left
	}
	return right
}
