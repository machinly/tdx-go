package tdx

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceInventoryMatchesCapabilityCatalogAndExcludesL2(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("..", "testdata", "inventory", "tqcenter.json"))
	if err != nil {
		t.Fatal(err)
	}
	var inventory struct {
		Version     string   `json:"source_version"`
		SHA256      string   `json:"sha256"`
		Snapshot    string   `json:"snapshot_path"`
		MethodCount int      `json:"public_method_count"`
		DedicatedL2 bool     `json:"dedicated_l2_api"`
		Exports     []string `json:"dll_exports"`
	}
	if err := json.Unmarshal(payload, &inventory); err != nil {
		t.Fatal(err)
	}
	if inventory.Version != TQCenterVersion || inventory.SHA256 != TQCenterSHA256 {
		t.Fatalf("inventory=%#v", inventory)
	}
	snapshot, err := os.ReadFile(filepath.Join("..", filepath.FromSlash(inventory.Snapshot)))
	if err != nil {
		t.Fatalf("read tqcenter source snapshot: %v", err)
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256(snapshot)); digest != TQCenterSHA256 {
		t.Fatalf("tqcenter source snapshot SHA-256 = %s, want %s", digest, TQCenterSHA256)
	}
	if inventory.MethodCount != len(CapabilityCatalog()) {
		t.Fatalf("inventory count=%d catalog=%d", inventory.MethodCount, len(CapabilityCatalog()))
	}
	if inventory.DedicatedL2 {
		t.Fatal("inventory unexpectedly declares a dedicated L2 API")
	}
	for _, capability := range CapabilityCatalog() {
		if strings.Contains(strings.ToLower(string(capability.ID)), "l2") || strings.Contains(strings.ToLower(capability.GoName), "l2") {
			t.Fatalf("unexpected L2 capability %#v", capability)
		}
	}
	exports := map[string]bool{}
	for _, name := range inventory.Exports {
		exports[name] = true
	}
	for _, capability := range CapabilityCatalog() {
		if capability.DLLExport != "" && !exports[capability.DLLExport] {
			t.Fatalf("%s uses unlisted export %s", capability.ID, capability.DLLExport)
		}
	}
}
