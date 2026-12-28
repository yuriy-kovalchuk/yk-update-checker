package registry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
)

func TestParseTerraformSource(t *testing.T) {
	tests := []struct {
		source           string
		wantNamespace    string
		wantProviderType string
		wantOK           bool
	}{
		{source: "hashicorp/vault", wantNamespace: "hashicorp", wantProviderType: "vault", wantOK: true},
		{source: "bpg/proxmox", wantNamespace: "bpg", wantProviderType: "proxmox", wantOK: true},
		{source: "registry.terraform.io/hashicorp/vault", wantNamespace: "hashicorp", wantProviderType: "vault", wantOK: true},
		{source: "example.com/hashicorp/aws", wantOK: false},   // custom registry host
		{source: "registry.terraform.io/a/b/c", wantOK: false}, // too many segments
		{source: "hashicorp", wantOK: false},                   // no type
		{source: "foo.com/bar", wantOK: false},                 // host-looking namespace
		{source: "", wantOK: false},
		{source: "ns/", wantOK: false},
	}
	for _, tc := range tests {
		ns, pt, ok := ParseTerraformSource(tc.source)
		if ok != tc.wantOK {
			t.Errorf("ParseTerraformSource(%q) ok = %v, want %v", tc.source, ok, tc.wantOK)
			continue
		}
		if ok && (ns != tc.wantNamespace || pt != tc.wantProviderType) {
			t.Errorf("ParseTerraformSource(%q) = (%q, %q), want (%q, %q)", tc.source, ns, pt, tc.wantNamespace, tc.wantProviderType)
		}
	}
}

func TestLatestStableProviderVersionSkipsPrereleases(t *testing.T) {
	body := terraformVersions{}
	for _, v := range []string{"4.0.0", "4.6.1", "5.0.0-beta1", "3.9.0"} {
		body.Versions = append(body.Versions, terraformProviderVersion{Version: v})
	}
	if got := latestStableProviderVersion(body); got != "4.6.1" {
		t.Errorf("latest = %q, want 4.6.1", got)
	}
	if got := latestStableProviderVersion(terraformVersions{}); got != "" {
		t.Errorf("empty = %q, want empty", got)
	}
}

func TestTerraformConstraintSatisfiedUsesTerraformSemantics(t *testing.T) {
	tests := []struct {
		constraint string
		version    string
		want       bool
	}{
		{"~> 4.0", "4.6.1", true},
		{"~> 4.0", "5.0.0", false},
		{"~> 0.16", "0.17.0", true}, // Terraform admits minors within the major, unlike Masterminds
		{"~> 0.16", "1.0.0", false},
		{"~> 0.100", "0.110.0", true},
	}
	for _, tc := range tests {
		got, err := TerraformConstraintSatisfied(tc.constraint, tc.version)
		if err != nil {
			t.Errorf("TerraformConstraintSatisfied(%q, %q): %v", tc.constraint, tc.version, err)
			continue
		}
		if got != tc.want {
			t.Errorf("TerraformConstraintSatisfied(%q, %q) = %v, want %v", tc.constraint, tc.version, got, tc.want)
		}
	}
	if _, err := TerraformConstraintSatisfied("not a constraint", "1.0.0"); err == nil || errkind.Of(err) != errkind.InvalidVersion {
		t.Errorf("bad constraint err = %v, want InvalidVersion kind", err)
	}
}

func TestLatestTerraformProviderRejectsNonDefaultSource(t *testing.T) {
	_, err := LatestTerraformProvider(context.Background(), NewIndexCache(), "example.com/hashicorp/aws")
	if err == nil || errkind.Of(err) != errkind.Unsupported {
		t.Errorf("err = %v, want Unsupported kind", err)
	}
}

func TestLatestTerraformProviderFetchesAndCaches(t *testing.T) {
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/providers/hashicorp/vault/versions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"versions":[{"version":"4.0.0"},{"version":"4.6.1"},{"version":"5.0.0-beta1"}]}`))
	}))
	defer ts.Close()

	cache := NewIndexCache()
	cache.terraformBase = ts.URL
	latest, err := LatestTerraformProvider(context.Background(), cache, "hashicorp/vault")
	if err != nil {
		t.Fatalf("LatestTerraformProvider: %v", err)
	}
	if latest != "4.6.1" {
		t.Errorf("latest = %q, want 4.6.1", latest)
	}
	if _, err := LatestTerraformProvider(context.Background(), cache, "hashicorp/vault"); err != nil {
		t.Fatalf("cached LatestTerraformProvider: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("registry fetched %d times, want 1 (memoized per scan)", got)
	}
}

func TestLatestTerraformProviderReportsRegistryErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	cache := NewIndexCache()
	cache.terraformBase = ts.URL
	if _, err := LatestTerraformProvider(context.Background(), cache, "nope/missing"); err == nil ||
		!strings.Contains(err.Error(), "404") {
		t.Errorf("err = %v, want a 404 error", err)
	}
}

// TestTerraformScopeMeasuresFromTheConstraint: a provider update carries a size, so a new major is not listed as an unsized change.
func TestTerraformScopeMeasuresFromTheConstraint(t *testing.T) {
	for _, tc := range []struct{ constraint, latest, want string }{
		{"~> 4.0", "5.30.0", BumpMajor},
		{"4.1.0", "4.2.0", BumpMinor},
		{"= 4.1.0", "4.1.3", BumpPatch},
		{">= 3.2, < 4.0", "4.0.1", BumpMajor},
		{"!= 3.1.0, ~> 3.0.1", "3.1.2", BumpMinor},
		{"< 5.0", "5.1.0", BumpUnknown},
	} {
		if got := TerraformScope(tc.constraint, tc.latest); got != tc.want {
			t.Errorf("TerraformScope(%q, %q) = %q, want %q", tc.constraint, tc.latest, got, tc.want)
		}
	}
}
