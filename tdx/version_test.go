package tdx

import (
	"regexp"
	"testing"
)

func TestReleaseAndCompatibilityVersions(t *testing.T) {
	for name, version := range map[string]string{"SDK": Version, "tqcenter": TQCenterVersion} {
		if !regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`).MatchString(version) {
			t.Fatalf("%s version = %q, want major.minor.patch", name, version)
		}
	}
	if TQCenterVersion == "" || TQCenterSHA256 == "" {
		t.Fatal("supplier wrapper version and digest must be locked")
	}
}
