package main

// The address a teacher is sent back to after signing in (safeNext) must stay on this server,
// however the browser reads it. Java comparison: a JUnit parameterized test plus a property test.

import (
	"net/url"
	"strings"
	"testing"
)

// browserTarget resolves next the way a browser does (the WHATWG URL rules): tabs and line breaks
// are dropped and "\" counts as "/". It returns the host the browser would go to.
func browserTarget(next string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		if r == '\\' {
			return '/'
		}
		return r
	}, strings.TrimLeft(next, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x0b\x0c\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f "))
	base, _ := url.Parse("https://kiko.example/teach/sign-in")
	ref, err := url.Parse(cleaned)
	if err != nil {
		return "unparseable"
	}
	return base.ResolveReference(ref).Host
}

func TestSafeNext(t *testing.T) {
	kept := []string{"/teach", "/quiz/00000000-0000-4000-8000-000000000001", "/tour?tour=abc", "/oauth/consent?authorization_id=x&y=1", "/teach#games"}
	for _, next := range kept {
		if got := safeNext(next); got != next {
			t.Errorf("safeNext(%q) = %q, want it kept", next, got)
		}
	}
	refused := []string{
		"", "teach", "https://evil.example/", "//evil.example", "/\\evil.example", "\\\\evil.example",
		"/\t/evil.example", "/\n/evil.example", "/\r/evil.example", "\t//evil.example", "/%2F/evil.example",
		"/\x00/evil.example", "javascript:alert(1)", "/\x7f",
	}
	for _, next := range refused {
		if got := safeNext(next); got != "/teach" {
			t.Errorf("safeNext(%q) = %q, want /teach", next, got)
		}
	}
}

// FuzzSafeNext: whatever comes in, the browser ends up on this server.
func FuzzSafeNext(f *testing.F) {
	for _, s := range []string{"/teach", "//evil.example", "/\t/evil.example", "/\\evil.example", "/a/../b", "/%09/x", "https://x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, next string) {
		got := safeNext(next)
		if host := browserTarget(got); host != "kiko.example" {
			t.Errorf("safeNext(%q) = %q, which a browser opens on %q", next, got, host)
		}
	})
}
