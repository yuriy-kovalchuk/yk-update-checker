package config

import "strings"

// CredRange gives the byte range of the user[:password] before a URL's host, or found=false when it carries none.
func CredRange(u string) (start, end int, found bool) {
	i := strings.Index(u, "://")
	rest, off := u, 0
	if i >= 0 {
		rest, off = u[i+3:], i+3
	}
	authority := rest
	if j := strings.IndexByte(authority, '/'); j >= 0 {
		authority = authority[:j]
	}
	// scp-style locations end in ":path", which is part of the URL, not a login.
	if i < 0 {
		if k := strings.LastIndexByte(authority, ':'); k > strings.LastIndexByte(authority, '@') {
			authority = authority[:k]
		}
	}
	at := strings.LastIndexByte(authority, '@')
	if at < 0 {
		return 0, 0, false
	}
	return off, off + at, true
}

// userinfo splits the user[:password] that a URL or scp-style location puts before the host.
func userinfo(u string) (user, pass string, found bool) {
	start, end, found := CredRange(u)
	if !found {
		return "", "", false
	}
	user, pass, _ = strings.Cut(u[start:end], ":")
	return user, pass, true
}
