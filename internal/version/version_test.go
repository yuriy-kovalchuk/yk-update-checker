package version

import "testing"

// The ldflags defaults must stay non-empty: the dashboard shows them.
func TestDefaultsAreSet(t *testing.T) {
	if Version == "" {
		t.Error("Version is empty")
	}
	if Commit == "" {
		t.Error("Commit is empty")
	}
	if GoVersion() == "" {
		t.Error("GoVersion is empty")
	}
}
