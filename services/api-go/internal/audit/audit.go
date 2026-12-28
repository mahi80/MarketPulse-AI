// Package audit provides an append-only JSON Lines audit log.
//
// Every material action (logins, order intents, strategy promotions, config changes)
// must be recorded here so the platform keeps a tamper-evident history.
package audit

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

// Event is one line in the audit log.
type Event struct {
	Time    time.Time `json:"time"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Subject string    `json:"subject,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	// TenantID, Resource and TxID are optional correlation identifiers that let
	// operators reconcile audit events with workspace resources and durable
	// transaction journals.
	TenantID string `json:"tenant_id,omitempty"`
	Resource string `json:"resource,omitempty"`
	TxID     string `json:"tx_id,omitempty"`
}

// Logger serialises events as JSON lines. It is safe for concurrent use.
type Logger struct {
	mu          sync.Mutex
	w           io.Writer
	now         func() time.Time
	failures    uint64
	lastErr     error
	lastFailure time.Time
}

func New(w io.Writer) *Logger {
	return &Logger{w: w, now: time.Now}
}

// Append writes one event as a single JSON line. Zero Time is filled with now (UTC).
func (l *Logger) Append(ev Event) error {
	if ev.Time.IsZero() {
		ev.Time = l.now().UTC()
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("audit: marshal event: %w", err)
	}
	b = append(b, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()
	if err := writeFull(l.w, b); err != nil {
		l.failures++
		l.lastErr = fmt.Errorf("audit: write event: %w", err)
		l.lastFailure = l.now().UTC()
		return l.lastErr
	}
	return nil
}

// writeFull writes all of b, treating a zero-byte write as io.ErrShortWrite.
// Partial writes followed by an error are surfaced; partial writes with a nil
// error are resumed so a single event never silently lands truncated.
func writeFull(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if n > 0 {
			b = b[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// FailureCount returns the number of failed append attempts since startup.
func (l *Logger) FailureCount() uint64 {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.failures
}

// LastError returns the most recent append failure, if any. The error is
// sticky: a later success does not clear it so readiness stays failed until an
// operator repairs the log and restarts the process.
func (l *Logger) LastError() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastErr
}

// LastFailure returns the time of the most recent append failure.
func (l *Logger) LastFailure() time.Time {
	if l == nil {
		return time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastFailure
}

// Healthy reports whether no append failure has been recorded.
func (l *Logger) Healthy() bool { return l.LastError() == nil }
