package audit

import (
	"bufio"
	"bytes"
	"encoding/json"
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
