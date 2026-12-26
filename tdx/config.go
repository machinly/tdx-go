package tdx

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

const (
	DefaultDLLPath          = `D:\new_tdx64\PYPlugins\TPythClient.dll`
	DefaultPoolSize         = 4
	DefaultQueueLimit       = 64
	DefaultABIPythonVersion = 314
)

// Config controls the worker pool and its safety policy.
type Config struct {
	DLLPath         string
	WorkerPath      string
	RegistrationDir string
	PoolSize        int
	MinReady        int
	QueueLimit      int
	RunMode         int32
	// RunModeSet permits an explicit zero RunMode. When false, a zero value is
	// normalized to the normal out-of-client mode (-1).
	RunModeSet       bool
	ABIPythonVersion int32
	DefaultTimeout   time.Duration
	CallGracePeriod  time.Duration
	Restart          RestartPolicy
	Safety           SafetyPolicy
	Logger           *slog.Logger

	workerArgs    []string
	workerEnv     []string
	disableRepair bool
}

// DisableWorkerRepair prevents every worker replacement after the initial
// startup attempt. Call before Open when the connection budget is one-shot.
func (config *Config) DisableWorkerRepair() { config.disableRepair = true }

type RestartPolicy struct {
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	MaxAttempts    int
}

// SafetyPolicy keeps effectful capabilities disabled unless the embedding
// application opts in deliberately.
type SafetyPolicy struct {
	AllowClientWrites bool
	AllowAccountRead  bool
	AllowTrading      bool
	AllowSourceSend   bool
	AllowedAccounts   []string
}

func DefaultConfig() Config {
	return Config{
		DLLPath:          DefaultDLLPath,
		PoolSize:         DefaultPoolSize,
		MinReady:         DefaultPoolSize,
		QueueLimit:       DefaultQueueLimit,
		RunMode:          -1,
		ABIPythonVersion: DefaultABIPythonVersion,
		DefaultTimeout:   60 * time.Second,
		CallGracePeriod:  2 * time.Second,
		Restart: RestartPolicy{
			InitialBackoff: 250 * time.Millisecond,
			MaxBackoff:     10 * time.Second,
			MaxAttempts:    0,
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func (config Config) normalized() (Config, error) {
	defaults := DefaultConfig()
	if config.DLLPath == "" {
		config.DLLPath = defaults.DLLPath
	}
	absoluteDLL, err := filepath.Abs(config.DLLPath)
	if err != nil {
		return Config{}, fmt.Errorf("resolve DLL path: %w", err)
	}
	config.DLLPath = filepath.Clean(absoluteDLL)
	if config.PoolSize == 0 {
		config.PoolSize = defaults.PoolSize
	}
	if config.MinReady == 0 {
		config.MinReady = config.PoolSize
	}
	if config.QueueLimit == 0 {
		config.QueueLimit = defaults.QueueLimit
	}
	if config.RunMode == 0 && !config.RunModeSet {
		config.RunMode = defaults.RunMode
	}
	if config.ABIPythonVersion == 0 {
		config.ABIPythonVersion = defaults.ABIPythonVersion
	}
	if config.DefaultTimeout == 0 {
		config.DefaultTimeout = defaults.DefaultTimeout
	}
	if config.CallGracePeriod == 0 {
		config.CallGracePeriod = defaults.CallGracePeriod
	}
	if config.Restart.InitialBackoff == 0 {
		config.Restart.InitialBackoff = defaults.Restart.InitialBackoff
	}
	if config.Restart.MaxBackoff == 0 {
		config.Restart.MaxBackoff = defaults.Restart.MaxBackoff
	}
	if config.Logger == nil {
		config.Logger = defaults.Logger
	}
	if config.WorkerPath == "" {
		executable, executableErr := os.Executable()
		if executableErr != nil {
			return Config{}, fmt.Errorf("resolve executable for worker discovery: %w", executableErr)
		}
		config.WorkerPath = filepath.Join(filepath.Dir(executable), "tdx-worker.exe")
	}
	absoluteWorker, err := filepath.Abs(config.WorkerPath)
	if err != nil {
		return Config{}, fmt.Errorf("resolve worker path: %w", err)
	}
	config.WorkerPath = filepath.Clean(absoluteWorker)
	if config.RegistrationDir != "" {
		absoluteRegistrationDir, resolveErr := filepath.Abs(config.RegistrationDir)
		if resolveErr != nil {
			return Config{}, fmt.Errorf("resolve registration directory: %w", resolveErr)
		}
		config.RegistrationDir = filepath.Clean(absoluteRegistrationDir)
	}

	switch {
	case config.PoolSize < 1:
		return Config{}, errors.New("pool size must be at least 1")
	case config.MinReady < 1 || config.MinReady > config.PoolSize:
		return Config{}, fmt.Errorf("min ready must be within 1..%d", config.PoolSize)
	case config.QueueLimit < 0:
		return Config{}, errors.New("queue limit cannot be negative")
	case config.DefaultTimeout < time.Millisecond:
		return Config{}, errors.New("default timeout must be at least 1ms")
	case config.CallGracePeriod < 0:
		return Config{}, errors.New("call grace period cannot be negative")
	case config.Restart.InitialBackoff < 0 || config.Restart.MaxBackoff < 0:
		return Config{}, errors.New("restart backoff cannot be negative")
	case config.Restart.MaxBackoff > 0 && config.Restart.InitialBackoff > config.Restart.MaxBackoff:
		return Config{}, errors.New("initial restart backoff exceeds maximum")
	}
	return config, nil
}
