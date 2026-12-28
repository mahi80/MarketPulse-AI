package accounts

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	encoded, err := hashPassword("correct horse battery", 2000, bytes.NewReader(make([]byte, 64)))
	if err != nil {
		t.Fatalf("hashPassword: %v", err)
	}
	if !strings.HasPrefix(encoded, "pbkdf2-sha256$2000$") {
		t.Fatalf("unexpected encoded format: %q", encoded)
	}
	if strings.Contains(encoded, "correct horse battery") {
		t.Fatalf("encoded hash contains plaintext password")
	}
	if !verifyPassword(encoded, "correct horse battery") {
		t.Fatal("verifyPassword rejected correct password")
	}
	if verifyPassword(encoded, "wrong password") {
		t.Fatal("verifyPassword accepted wrong password")
	}
	// A fresh random salt must produce a different verifier for the same password.
	other, err := hashPassword("correct horse battery", 2000, bytes.NewReader(bytes.Repeat([]byte{1}, 64)))
	if err != nil {
		t.Fatalf("hashPassword second: %v", err)
	}
	if other == encoded {
		t.Fatal("different salts produced identical verifiers")
	}
	if !verifyPassword(other, "correct horse battery") {
		t.Fatal("second verifier rejected correct password")
	}
}

func TestPasswordHashRejectsMalformedVerifiers(t *testing.T) {
	if _, err := hashPassword("x", 0, bytes.NewReader(make([]byte, 16))); err == nil {
		t.Fatal("expected error for zero iterations")
	}
	if _, err := hashPassword("x", maxIterations+1, bytes.NewReader(make([]byte, 16))); err == nil {
		t.Fatal("expected error for excessive iterations")
	}
	if _, err := hashPassword("x", 100, bytes.NewReader(make([]byte, 4))); err == nil {
		t.Fatal("expected error for short salt reader")
	}
	salt := base64.RawStdEncoding.EncodeToString(make([]byte, 16))
	key := base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	cases := []string{
		"",
		"plaintext",
		"bcrypt$10$" + salt + "$" + key,
		"pbkdf2-sha256$abc$" + salt + "$" + key,
		"pbkdf2-sha256$0$" + salt + "$" + key,
		"pbkdf2-sha256$999999999$" + salt + "$" + key,
		"pbkdf2-sha256$100$not-base64!$" + key,
		"pbkdf2-sha256$100$" + salt + "$!bad",
		"pbkdf2-sha256$100$c2FsdA$" + key, // salt shorter than 8 bytes
		"pbkdf2-sha256$100$" + salt,
	}
	for _, tc := range cases {
		if verifyPassword(tc, "anything") {
			t.Fatalf("malformed verifier accepted: %q", tc)
		}
	}
}

func TestPBKDF2SHA256KnownVector(t *testing.T) {
	got := pbkdf2SHA256([]byte("password"), []byte("salt"), 1, 32)
	want := "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"
	if gotHex := bytesToHex(got); gotHex != want {
		t.Fatalf("PBKDF2 vector = %s, want %s", gotHex, want)
	}
}

func bytesToHex(b []byte) string {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, v := range b {
		out = append(out, hexDigits[v>>4], hexDigits[v&0x0f])
	}
	return string(out)
}
