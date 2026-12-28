package main

import (
	"os"
	"strings"
	"testing"
)

// TestBuilderUsesTargetPlatform prevents an amd64 executable from shipping inside the arm64 image.
func TestBuilderUsesTargetPlatform(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"TARGETOS", "TARGETARCH"} {
		if !strings.Contains(string(b), "\nARG "+arg+"\n") {
			t.Errorf("let BuildKit supply %s without a default", arg)
		}
	}
}
