package marketdata

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// DecodeTOTPSecret decodes a base32 TOTP secret (spaces, hyphens and padding
// ignored, case-insensitive).
func DecodeTOTPSecret(secret string) ([]byte, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(secret))
	cleaned = strings.NewReplacer(" ", "", "-", "", "=", "").Replace(cleaned)
	if cleaned == "" {
		return nil, fmt.Errorf("angelone: ANGEL_ONE_TOTP_SECRET is empty")
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("angelone: ANGEL_ONE_TOTP_SECRET is not valid base32")
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("angelone: ANGEL_ONE_TOTP_SECRET is empty")
	}
	return key, nil
}

// GenerateTOTP returns the RFC 6238 HMAC-SHA1 6-digit code for t (30s step).
func GenerateTOTP(secret []byte, t time.Time) string {
	counter := uint64(t.Unix() / 30)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]) << 16) |
		(uint32(sum[offset+2]) << 8) |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", code%1_000_000)
}
