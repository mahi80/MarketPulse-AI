// Package auth provides API-key authentication for the HTTP edge. Keys are
// configured through API_KEYS as comma-separated actor:scope:secret entries;
// only SHA-256 hashes of secrets are kept in memory and comparisons run in
// constant time. Secrets are never echoed in errors or logs.
package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Scope is the permission granted to an API key.
type Scope string

const (
	// ScopeRead allows read-only endpoints (GET/HEAD/OPTIONS).
	ScopeRead Scope = "read"
	// ScopeWrite allows reads plus state-changing endpoints.
	ScopeWrite Scope = "write"
)

const (
	// MinSecretLen is the minimum accepted secret length.
	MinSecretLen = 16
	// MaxSecretLen is the maximum accepted secret length.
	MaxSecretLen = 512
)

var actorRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

// Principal is the authenticated identity attached to a request.
type Principal struct {
	Actor string
	Scope Scope
}

// CanWrite reports whether the principal may call mutating endpoints.
func (p Principal) CanWrite() bool { return p.Scope == ScopeWrite }

type key struct {
	actor string
	scope Scope
	hash  [sha256.Size]byte
}

// Authenticator verifies API-key tokens. A zero or empty Authenticator is
// disabled and authenticates nobody; callers decide how to treat disabled mode.
type Authenticator struct {
	keys []key
}

// ParseKeys parses API_KEYS. An empty or whitespace-only value returns a
// disabled Authenticator and no error. Entries are comma-separated
// actor:scope:secret values: actor must be lowercase [a-z0-9][a-z0-9._-]{0,39},
// scope must be read or write, and secret must be 16..512 characters without
// whitespace or control characters. Duplicate actors and duplicate secrets are
// rejected. Returned errors identify the entry and actor but never the secret.
func ParseKeys(raw string) (*Authenticator, error) {
	a := &Authenticator{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return a, nil
	}
	seenActors := map[string]int{}
	for i, part := range strings.Split(raw, ",") {
		n := i + 1
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("API_KEYS entry %d is empty", n)
		}
		fields := strings.SplitN(part, ":", 3)
		if len(fields) != 3 {
			return nil, fmt.Errorf("API_KEYS entry %d must be actor:scope:secret", n)
		}
		actor := strings.TrimSpace(fields[0])
		scope := Scope(strings.TrimSpace(fields[1]))
		// Secrets cannot contain whitespace, so trimming the field only removes
		// optional padding around the entry's colons.
		secret := strings.TrimSpace(fields[2])
		if !actorRe.MatchString(actor) {
			return nil, fmt.Errorf("API_KEYS entry %d: actor must match [a-z0-9][a-z0-9._-]{0,39}", n)
		}
		if scope != ScopeRead && scope != ScopeWrite {
			return nil, fmt.Errorf("API_KEYS entry %d (%s): scope must be read or write", n, actor)
		}
		if err := validateSecret(secret); err != nil {
			return nil, fmt.Errorf("API_KEYS entry %d (%s): %v", n, actor, err)
		}
		if prev, dup := seenActors[actor]; dup {
			return nil, fmt.Errorf("API_KEYS entries %d and %d share actor %q", prev, n, actor)
		}
		seenActors[actor] = n
		sum := sha256.Sum256([]byte(secret))
		for _, k := range a.keys {
			if subtle.ConstantTimeCompare(k.hash[:], sum[:]) == 1 {
				return nil, fmt.Errorf("API_KEYS entry %d (%s): secret is already used by actor %q", n, actor, k.actor)
			}
		}
		a.keys = append(a.keys, key{actor: actor, scope: scope, hash: sum})
	}
	return a, nil
}

func validateSecret(secret string) error {
	if len(secret) < MinSecretLen {
		return fmt.Errorf("secret must be at least %d characters", MinSecretLen)
	}
	if len(secret) > MaxSecretLen {
		return fmt.Errorf("secret must be at most %d characters", MaxSecretLen)
	}
	for _, r := range secret {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("secret must not contain whitespace or control characters")
		}
	}
	return nil
}

// KeyDescriptor exposes a configured key's metadata and secret hash (never the
// raw secret) for inventory/migration into the account database.
type KeyDescriptor struct {
	Actor   string
	Scope   Scope
	HashHex string
}

// Descriptors returns non-secret metadata for all configured keys.
func (a *Authenticator) Descriptors() []KeyDescriptor {
	if a == nil || len(a.keys) == 0 {
		return nil
	}
	out := make([]KeyDescriptor, 0, len(a.keys))
	for _, k := range a.keys {
		out = append(out, KeyDescriptor{Actor: k.actor, Scope: k.scope, HashHex: hex.EncodeToString(k.hash[:])})
	}
	return out
}

// Enabled reports whether any API keys are configured.
func (a *Authenticator) Enabled() bool { return a != nil && len(a.keys) > 0 }

// Disabled reports whether authentication is turned off.
func (a *Authenticator) Disabled() bool { return !a.Enabled() }

// Authenticate verifies token and returns the matching principal. It compares
// against every configured key in constant time per key so timing does not
// reveal which entry matched.
func (a *Authenticator) Authenticate(token string) (Principal, bool) {
	if !a.Enabled() {
		return Principal{}, false
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return Principal{}, false
	}
	sum := sha256.Sum256([]byte(token))
	matched := -1
	for i := range a.keys {
		if subtle.ConstantTimeCompare(a.keys[i].hash[:], sum[:]) == 1 && matched == -1 {
			matched = i
		}
	}
	if matched < 0 {
		return Principal{}, false
	}
	k := a.keys[matched]
	return Principal{Actor: k.actor, Scope: k.scope}, true
}
