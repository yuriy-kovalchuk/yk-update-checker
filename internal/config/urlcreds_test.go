package config

import "testing"

// TestCredRange: the credential span of URLs and scp-style locations — scheme, authority, ":path" trim and the last "@" — the one parser RedactURL and the URL validation share.
func TestCredRange(t *testing.T) {
	for _, tc := range []struct {
		in    string
		cred  string
		found bool
	}{
		{"https://u:pass@host.com/org/repo.git", "u:pass", true},
		{"https://host.com/org/repo.git", "", false},
		{"http://tok@127.0.0.1:8080/x", "tok", true},
		{"git@github.com:org/repo.git", "git", true},
		{"user:pw@example.com:org/repo.git", "user:pw", true},
		{"/srv/git/a.git", "", false},
		{"https://example.com/a@b.git", "", false}, // @ in the path, not a login
		{"host:path", "", false},                   // scp-style without credentials
	} {
		start, end, found := CredRange(tc.in)
		if found != tc.found {
			t.Errorf("CredRange(%q) found = %v, want %v", tc.in, found, tc.found)
			continue
		}
		if !found {
			continue
		}
		if cred := tc.in[start:end]; cred != tc.cred {
			t.Errorf("CredRange(%q) cred = %q, want %q", tc.in, cred, tc.cred)
		}
		if end >= len(tc.in) || tc.in[end] != '@' {
			t.Errorf("CredRange(%q): the byte after the range is not the @ that ends the credentials", tc.in)
		}
	}
}
