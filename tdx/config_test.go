package tdx

import (
	"testing"
)

func TestConfigNormalizationUsesFourWorkersAndOutOfClientMode(t *testing.T) {
	t.Parallel()
	config, err := (Config{}).normalized()
	if err != nil {
		t.Fatal(err)
	}
	if config.PoolSize != 4 || config.MinReady != 4 || config.RunMode != -1 || config.QueueLimit != DefaultQueueLimit {
		t.Fatalf("normalized=%#v", config)
	}
	if config.DLLPath == "" || config.WorkerPath == "" {
		t.Fatalf("paths were not resolved: %#v", config)
	}
}

func TestConfigCanExplicitlyUseZeroRunMode(t *testing.T) {
	t.Parallel()
	config, err := (Config{RunMode: 0, RunModeSet: true}).normalized()
	if err != nil {
		t.Fatal(err)
	}
	if config.RunMode != 0 {
		t.Fatalf("run mode=%d", config.RunMode)
	}
}

func TestConfigRejectsInvalidPoolAndRestartBounds(t *testing.T) {
	t.Parallel()
	tests := []Config{
		{PoolSize: -1},
		{PoolSize: 2, MinReady: 3},
		{Restart: RestartPolicy{InitialBackoff: 2, MaxBackoff: 1}},
	}
	for _, config := range tests {
		if _, err := config.normalized(); err == nil {
			t.Fatalf("expected invalid config: %#v", config)
		}
	}
}

func TestCapabilityCatalogReturnsIndependentCopy(t *testing.T) {
	t.Parallel()
	first := CapabilityCatalog()
	first[0].GoName = "mutated"
	second := CapabilityCatalog()
	if second[0].GoName == "mutated" {
		t.Fatal("capability catalog leaked mutable backing storage")
	}
}
