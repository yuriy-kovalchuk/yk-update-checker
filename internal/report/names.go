package report

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/scan"
)

// RepoID is a short, stable, label-safe identifier of a repository name.
func RepoID(repo string) string { return shortHash(repo) }

// RepositoryScanName is the object name of a repository's RepositoryScan.
func RepositoryScanName(repo string) string { return dnsName(repo, 46) + "-" + shortHash(repo) }

// DependencyName names one reference after its identity (the pinned version and any digest pin included: either makes a new reference), so a rescan updates the same object.
func DependencyName(r scan.Result) string {
	id := strings.Join([]string{r.Source, r.Type, r.Path, r.Chart, r.Dependency, r.CurrentVersion, r.PinnedDigest}, "\x00")
	return dependencyPrefix(r.Source) + dnsName(r.Type, 10) + "-" + shortHash(id)
}

// dnsName lowercases s into a DNS-1123 fragment; the hash callers append keeps names unique however much this changes.
func dnsName(s string, maxLen int) string {
	b := []byte(strings.ToLower(s))
	for i, c := range b {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			b[i] = '-'
		}
	}
	out := strings.Trim(string(b[:min(len(b), maxLen)]), "-")
	if out == "" {
		return "x"
	}
	return out
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func dependencyPrefix(repo string) string { return dnsName(repo, 30) + "-" }
