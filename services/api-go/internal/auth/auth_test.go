package auth

import (
	"strings"
	"testing"
)

func TestParseKeysEmptyDisables(t *testing.T) {
	for _, raw := range []string{"", "   ", "\t\n"} {
		a, err := ParseKeys(raw)
		if err != nil {
			t.Fatalf("ParseKeys(%q): %v", raw, err)
		}
		if a.Enabled() || !a.Disabled() {
			t.Fatalf("ParseKeys(%q) should be disabled", raw)
		}
		if _, ok := a.Authenticate("anything-at-all-1234"); ok {
			t.Fatalf("disabled authenticator accepted a token")
		}
	}
	var nilAuth *Authenticator
	if nilAuth.Enabled() || !nilAuth.Disabled() {
		t.Fatalf("nil authenticator should be disabled")
	}
	if _, ok := nilAuth.Authenticate("anything-at-all-1234"); ok {
		t.Fatalf("nil authenticator accepted a token")
	}
}

func TestParseKeysAndAuthenticate(t *testing.T) {
	readerSecret := "reader-secret-0123456789"
	writerSecret := "writer-secret-fedcba9876"
	a, err := ParseKeys(" reader : read : " + readerSecret + " , trader:write:" + writerSecret + " ")
	if err != nil {
		t.Fatalf("ParseKeys: %v", err)
	}
	if !a.Enabled() || a.Disabled() {
		t.Fatalf("expected enabled authenticator")
	}

	cases := []struct {
		name    string
		token   string
		wantOK  bool
		actor   string
		scope   Scope
		canWrit bool
	}{
		{"reader", readerSecret, true, "reader", ScopeRead, false},
		{"reader with spaces", "  " + readerSecret + "  ", true, "reader", ScopeRead, false},
		{"writer", writerSecret, true, "trader", ScopeWrite, true},
		{"wrong", "not-a-real-secret-1234567890", false, "", "", false},
		{"empty", "   ", false, "", "", false},
		{"prefix", readerSecret[:15], false, "", "", false},
	}
	for _, tc := range cases {
		p, ok := a.Authenticate(tc.token)
		if ok != tc.wantOK {
			t.Fatalf("%s: ok = %v, want %v", tc.name, ok, tc.wantOK)
		}
		if !ok {
			continue
		}
		if p.Actor != tc.actor || p.Scope != tc.scope || p.CanWrite() != tc.canWrit {
			t.Fatalf("%s: principal = %+v canWrite=%v", tc.name, p, p.CanWrite())
		}
	}

	// Only hashed secrets are retained in memory.
	for _, k := range a.keys {
		if string(k.hash[:]) == readerSecret || string(k.hash[:]) == writerSecret {
			t.Fatalf("authenticator retained a plaintext secret")
		}
	}
}

func TestParseKeysRejectsMalformedWithoutLeakingSecrets(t *testing.T) {
	const secret = "0123456789abcdef"
	const other = "fedcba9876543210"
	longActor := strings.Repeat("a", 41)
	cases := []struct {
		name   string
		raw    string
		needle string
	}{
		{"missing fields", "reader:read", "actor:scope:secret"},
		{"empty entry", "reader:read:" + secret + ",", "entry 2 is empty"},
		{"empty middle entry", "reader:read:" + secret + ", ,trader:write:" + other, "entry 2 is empty"},
		{"short secret", "reader:read:short", "at least 16"},
		{"long secret", "reader:read:" + strings.Repeat("x", MaxSecretLen+1), "at most 512"},
		{"secret whitespace", "reader:read:0123456789 abcdef", "whitespace"},
		{"secret control", "reader:read:0123456789abc\tdef", "whitespace"},
		{"upper actor", "Reader:read:" + secret, "actor must match"},
		{"bad actor start", ".reader:read:" + secret, "actor must match"},
		{"long actor", longActor + ":read:" + secret, "actor must match"},
		{"bad scope", "reader:admin:" + secret, "scope must be read or write"},
		{"duplicate actor", "reader:read:" + secret + ",reader:write:" + other, `share actor "reader"`},
		{"duplicate secret", "reader:read:" + secret + ",trader:write:" + secret, "secret is already used"},
	}
	for _, tc := range cases {
		_, err := ParseKeys(tc.raw)
		if err == nil {
			t.Errorf("%s: expected error", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.needle) {
			t.Errorf("%s: err = %q, want %q", tc.name, err, tc.needle)
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), other) {
			t.Errorf("%s: error leaked secret: %q", tc.name, err)
		}
	}
}
