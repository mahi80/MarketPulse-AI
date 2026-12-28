package marketdata

import (
	"testing"
	"time"
)

func TestGenerateTOTPKnownVector(t *testing.T) {
	// RFC 6238 SHA1 test secret is ASCII "12345678901234567890".
	key, err := DecodeTOTPSecret("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ")
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	if got := GenerateTOTP(key, time.Unix(59, 0).UTC()); got != "287082" {
		t.Fatalf("TOTP at T=59 = %q, want 287082", got)
	}
}

func TestDecodeTOTPSecretFormats(t *testing.T) {
	key, err := DecodeTOTPSecret(" gezd gnbv-gy3t qojq gezd gnbv gy3t qojq== ")
	if err != nil {
		t.Fatalf("decode padded lowercase secret: %v", err)
	}
	if len(key) != 20 {
		t.Fatalf("decode length = %d, want 20", len(key))
	}
	if _, err := DecodeTOTPSecret("not base32 !!!"); err == nil {
		t.Fatal("expected error for invalid base32 secret")
	}
	if _, err := DecodeTOTPSecret("   "); err == nil {
		t.Fatal("expected error for empty secret")
	}
}
