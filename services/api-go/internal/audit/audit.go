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
}

// Logger serialises events as JSON lines. It is safe for concurrent use.
type Logger struct {
	mu  sync.Mutex
	w   io.Writer
	now func() time.Time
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
	if _, err := l.w.Write(b); err != nil {
		return fmt.Errorf("audit: write event: %w", err)
	}
	return nil
}
