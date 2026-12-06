package scan

import (
	"fmt"
	"testing"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/extractor"
)

// TestCapSkipsDedupesAndCaps: repeats of one skip collapse into a counted entry, and a repository that skips more than MaxSkippedRefs distinct references keeps the first ones.
func TestCapSkipsDedupesAndCaps(t *testing.T) {
	got := capSkips([]extractor.SkippedRef{
		{Name: "a", Reason: "templated reference"},
		{Name: "b", Reason: "base image is a build argument"},
		{Name: "a", Reason: "templated reference"},
		{Name: "a", Reason: "templated reference"},
		{Name: "b", Reason: "base image is a build argument"},
	})
	want := []extractor.SkippedRef{
		{Name: "a", Reason: "templated reference", Count: 3},
		{Name: "b", Reason: "base image is a build argument", Count: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("capSkips = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("capSkips[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestCapSkipsCapsAtMaxSkippedRefs: beyond the cap the first entries win and a kept entry keeps counting, so one chatty repo cannot bury the report.
func TestCapSkipsCapsAtMaxSkippedRefs(t *testing.T) {
	var in []extractor.SkippedRef
	for i := range MaxSkippedRefs + 10 {
		in = append(in, extractor.SkippedRef{Name: fmt.Sprintf("ref-%02d", i), Reason: "r"})
	}
	in = append(in, extractor.SkippedRef{Name: "ref-00", Reason: "r"})

	got := capSkips(in)
	if len(got) != MaxSkippedRefs {
		t.Fatalf("capSkips returned %d entries, want %d", len(got), MaxSkippedRefs)
	}
	if got[0].Name != "ref-00" || got[0].Count != 2 {
		t.Errorf("first entry = %+v, want ref-00 counted twice", got[0])
	}
	if got[MaxSkippedRefs-1].Name != fmt.Sprintf("ref-%02d", MaxSkippedRefs-1) {
		t.Errorf("last entry = %+v, want ref-%02d", got[MaxSkippedRefs-1], MaxSkippedRefs-1)
	}
}

// TestCapSkipsEmpty: nothing skipped stays nothing.
func TestCapSkipsEmpty(t *testing.T) {
	if got := capSkips(nil); got != nil {
		t.Errorf("capSkips(nil) = %+v, want nil", got)
	}
}
