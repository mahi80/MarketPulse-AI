package accounts

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	passwordAlgorithm = "pbkdf2-sha256"
	passwordKeyLen    = 32
	passwordSaltLen   = 16
	maxIterations     = 1_000_000
)

// hashPassword derives a PBKDF2-HMAC-SHA256 verifier using only the standard
// library. The encoded form is pbkdf2-sha256$<iterations>$<salt>$<key>.
func hashPassword(password string, iterations int, r io.Reader) (string, error) {
	if iterations <= 0 || iterations > maxIterations {
		return "", fmt.Errorf("invalid password iteration count")
	}
	salt := make([]byte, passwordSaltLen)
	if _, err := io.ReadFull(r, salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key := pbkdf2SHA256([]byte(password), salt, iterations, passwordKeyLen)
	return fmt.Sprintf("%s$%d$%s$%s",
		passwordAlgorithm,
		iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// passwordIterations returns the iteration count encoded in a verifier, or 0
// when the verifier is malformed.
func passwordIterations(encoded string) int {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != passwordAlgorithm {
		return 0
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations <= 0 || iterations > maxIterations {
		return 0
	}
	return iterations
}

// verifyPassword checks password against an encoded verifier in constant time
// for the derived key comparison. Malformed verifiers never match.
func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != passwordAlgorithm {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations <= 0 || iterations > maxIterations {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	actual := pbkdf2SHA256([]byte(password), salt, iterations, len(expected))
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// pbkdf2SHA256 implements PBKDF2 (RFC 8018) with HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte, iterations, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen
	var buf [4]byte
	derived := make([]byte, 0, numBlocks*hashLen)
	for block := 1; block <= numBlocks; block++ {
		prf.Reset()
		prf.Write(salt)
		buf[0] = byte(block >> 24)
		buf[1] = byte(block >> 16)
		buf[2] = byte(block >> 8)
		buf[3] = byte(block)
		prf.Write(buf[:])
		u := prf.Sum(nil)
		blockOut := make([]byte, len(u))
		copy(blockOut, u)
		for i := 1; i < iterations; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range blockOut {
				blockOut[j] ^= u[j]
			}
		}
		derived = append(derived, blockOut...)
	}
	return derived[:keyLen]
}
