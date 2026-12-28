package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAppendWritesOneJSONLinePerEvent(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf)
	l.now = func() time.Time { return time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC) }

	if err := l.Append(Event{Actor: "system", Action: "server_started"}); err != nil {
		t.Fatalf("append 1: %v", err)
	}
	if err := l.Append(Event{Actor: "user:42", Action: "order_intent", Subject: "NIFTY-FUT", Detail: "paper"}); err != nil {
		t.Fatalf("append 2: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %d: %q", len(lines), buf.String())
	}

	var first, second Event
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("line 0 not json: %v", err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatalf("line 1 not json: %v", err)
	}
	if first.Action != "server_started" || first.Actor != "system" {
		t.Fatalf("unexpected first event: %+v", first)
	}
	if !first.Time.Equal(time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("time not filled: %v", first.Time)
	}
	if second.Subject != "NIFTY-FUT" || second.Detail != "paper" {
		t.Fatalf("unexpected second event: %+v", second)
	}
	// Order preserved.
	if first.Action == second.Action {
		t.Fatalf("events out of order")
	}
}

func TestAppendConcurrentKeepsLinesIntact(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf)

	var wg sync.WaitGroup
	const n = 50
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.Append(Event{Actor: "test", Action: "ping"})
		}()
	}
	wg.Wait()

	sc := bufio.NewScanner(&buf)
	count := 0
	for sc.Scan() {
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("corrupt line %d: %v (%q)", count, err, sc.Text())
		}
		count++
	}
	if count != n {
		t.Fatalf("want %d events, got %d", n, count)
	}
}

type shortWriter struct {
	limit int
	wrote bytes.Buffer
}

func (w *shortWriter) Write(p []byte) (int, error) {
	if len(p) > w.limit {
		p = p[:w.limit]
	}
	n, _ := w.wrote.Write(p)
	return n, nil
}

type failingWriter struct{ err error }

func (w failingWriter) Write(p []byte) (int, error) { return len(p) / 2, w.err }

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) { return 0, nil }

func TestAppendSurfacesShortWriteAndPersistsFailureState(t *testing.T) {
	l := New(&shortWriter{limit: 7})
	if err := l.Append(Event{Actor: "a", Action: "b"}); err != nil {
		t.Fatalf("short writer that accepts progress should resume: %v", err)
	}
	if !l.Healthy() || l.FailureCount() != 0 {
		t.Fatalf("healthy=%v failures=%d", l.Healthy(), l.FailureCount())
	}

	z := New(zeroWriter{})
	if err := z.Append(Event{Actor: "a", Action: "b"}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("zero writer err = %v, want ErrShortWrite", err)
	}
	if z.Healthy() || z.FailureCount() != 1 || z.LastError() == nil || z.LastFailure().IsZero() {
		t.Fatalf("failure state not recorded: healthy=%v failures=%d last=%v at=%v", z.Healthy(), z.FailureCount(), z.LastError(), z.LastFailure())
	}
}

func TestAppendSurfacesWriteErrorAndRemainsUnhealthyAfterSuccess(t *testing.T) {
	boom := errors.New("disk full")
	f := failingWriter{err: boom}
	l := New(f)
	if err := l.Append(Event{Actor: "a", Action: "b"}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if l.Healthy() || l.FailureCount() != 1 {
		t.Fatalf("healthy=%v failures=%d", l.Healthy(), l.FailureCount())
	}
	// Swap to a working writer; the failure must remain sticky for readiness.
	l.mu.Lock()
	l.w = io.Discard
	l.mu.Unlock()
	if err := l.Append(Event{Actor: "a", Action: "c"}); err != nil {
		t.Fatalf("append after repair: %v", err)
	}
	if l.Healthy() || l.FailureCount() != 1 {
		t.Fatalf("failure state cleared unexpectedly: healthy=%v failures=%d", l.Healthy(), l.FailureCount())
	}
}
