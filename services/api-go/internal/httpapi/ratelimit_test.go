package httpapi

import (
	"fmt"
	"testing"
	"time"
)

func TestRateLimiterBoundsEntriesAndPrunesIdleKeys(t *testing.T) {
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	// Attacker-controlled keys cannot grow the map beyond maxEntries.
	l := newRateLimiter(3, time.Minute, 5*time.Minute, time.Hour)
	l.maxEntries = 3
	l.now = func() time.Time { return now }
	for i := 0; i < 50; i++ {
		l.Fail(fmt.Sprintf("attacker-%d", i))
	}
	if len(l.entries) > 3 {
		t.Fatalf("entries = %d, want <= 3", len(l.entries))
	}

	// Idle entries are pruned when room is needed.
	prune := newRateLimiter(5, time.Second, time.Second, time.Second)
	prune.maxEntries = 2
	prune.now = func() time.Time { return now }
	base := now
	prune.Fail("old-1")
	prune.Fail("old-2")
	now = base.Add(5 * time.Second)
	prune.Fail("fresh")
	if len(prune.entries) != 1 {
		t.Fatalf("entries after pruning = %d, want 1", len(prune.entries))
	}
	if _, ok := prune.entries["fresh"]; !ok {
		t.Fatal("fresh entry missing after pruning idle entries")
	}
	for _, old := range []string{"old-1", "old-2"} {
		if _, ok := prune.entries[old]; ok {
			t.Fatalf("idle entry %q was not pruned", old)
		}
	}

	// Active lockouts survive idle pruning and unblocked entries are evicted
	// first if the cap is still reached.
	now = base
	active := newRateLimiter(2, 10*time.Second, time.Hour, time.Hour)
	active.maxEntries = 2
	active.now = func() time.Time { return now }
	active.Fail("victim")
	active.Fail("victim")
	if blocked, _ := active.Blocked("victim"); !blocked {
		t.Fatal("victim should be blocked")
	}
	now = base.Add(40 * time.Second) // older than 2*window, still locked
	active.Fail("other")
	active.Fail("third")
	if len(active.entries) > 2 {
		t.Fatalf("active entries = %d, want <= 2", len(active.entries))
	}
	if _, ok := active.entries["victim"]; !ok {
		t.Fatal("active lockout entry was evicted while an unblocked entry was available")
	}

	// If every entry is locked, the oldest blocked entry is evicted rather than
	// allowing unbounded growth.
	now = base
	blockedOnly := newRateLimiter(1, time.Minute, time.Hour, time.Hour)
	blockedOnly.maxEntries = 1
	blockedOnly.now = func() time.Time { return now }
	blockedOnly.Fail("first")
	now = base.Add(time.Second)
	blockedOnly.Fail("second")
	if len(blockedOnly.entries) > 1 {
		t.Fatalf("blocked entries = %d, want <= 1", len(blockedOnly.entries))
	}
	if _, ok := blockedOnly.entries["first"]; ok {
		t.Fatal("oldest blocked entry should have been evicted at capacity")
	}
}
