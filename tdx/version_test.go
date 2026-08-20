package tdx

import "testing"

func TestReleaseVersionTracksTQCenterVersion(t *testing.T) {
	if Version != TQCenterVersion {
		t.Fatalf("Version = %q, want tqcenter version %q", Version, TQCenterVersion)
	}
	if TQCenterVersion == "" || TQCenterSHA256 == "" {
		t.Fatal("supplier wrapper version and digest must be locked")
	}
}
