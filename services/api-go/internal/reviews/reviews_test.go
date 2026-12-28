package reviews

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/fills"
)

func testEvidence(runID, importID, symbol string) Evidence {
	return Evidence{
		Symbol: symbol,
		Run: RunMeta{
			CreatedAt:        time.Date(2026, 12, 20, 9, 15, 0, 0, time.UTC),
			Strategy:         "sma_cross",
			InputFingerprint: "abc123",
		},
		Import: ImportMeta{
			ImportedAt:      "2026-12-21T10:00:00Z",
			Source:          "broker",
			FileName:        "fills.csv",
			Rows:            3,
			Accepted:        3,
			ChargesIncluded: true,
			TotalCharges:    24.72,
		},
		Reconcile: fills.Report{
			Version:            fills.ReconcileVersion,
			RunID:              runID,
			ImportID:           importID,
			Symbol:             strings.ToUpper(symbol),
			Matched:            1,
			ExpectedTrades:     1,
			ActualTrades:       1,
			ChargesIncluded:    true,
			TotalGrossDiff:     5,
			TotalNetDiff:       -4.72,
			TotalExpectedCosts: 20,
			TotalActualCharges: 24.72,
			Warnings:           []string{"a warning"},
			Assumptions:        []string{"an assumption"},
		},
	}
}

func TestCreateNormalizesAndFreezesEvidence(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, "api")
	at := time.Date(2026, 12, 22, 8, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return at }

	ev := testEvidence("run-1", "tb-1", "nifty")
	rev, err := s.Create(CreateInput{
		RunID:      " run-1 ",
		ImportID:   " tb-1 ",
		Title:      "  ",
		Hypothesis: " breakout holds ",
		Lesson:     "  wait for retest ",
		Tags:       []string{" Breakout ", "breakout", "", "Risk"},
	}, ev)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !idRe.MatchString(rev.ID) {
		t.Fatalf("id %q does not match review id pattern", rev.ID)
	}
	if rev.ID != "rv-20261222T083000Z-"+rev.ID[len(rev.ID)-8:] {
		t.Fatalf("id %q does not carry the creation timestamp", rev.ID)
	}
	if rev.Revision != 1 || rev.Actor != "api" {
		t.Fatalf("revision=%d actor=%q, want 1 / api", rev.Revision, rev.Actor)
	}
	if rev.Symbol != "NIFTY" || rev.Title != "NIFTY execution review" {
		t.Fatalf("symbol=%q title=%q", rev.Symbol, rev.Title)
	}
	if rev.Hypothesis != "breakout holds" || rev.Lesson != "wait for retest" {
		t.Fatalf("notes not trimmed: %q / %q", rev.Hypothesis, rev.Lesson)
	}
	if len(rev.Tags) != 2 || rev.Tags[0] != "Breakout" || rev.Tags[1] != "Risk" {
		t.Fatalf("tags = %v, want [Breakout Risk]", rev.Tags)
	}
	if rev.RunID != "run-1" || rev.ImportID != "tb-1" {
		t.Fatalf("ids not trimmed: %q / %q", rev.RunID, rev.ImportID)
	}
	want := Digest(ev.Reconcile)
	if len(want) != 64 || strings.Trim(want, "0123456789abcdef") != "" {
		t.Fatalf("digest %q is not a sha256 hex", want)
	}
	if rev.Evidence.ReconcileDigest != want {
		t.Fatalf("digest = %q, want %q", rev.Evidence.ReconcileDigest, want)
	}
	if !VerifyEvidence(rev) {
		t.Fatal("freshly created evidence failed verification")
	}
	if !rev.CreatedAt.Equal(at) || !rev.UpdatedAt.Equal(at) {
		t.Fatalf("timestamps = %v / %v", rev.CreatedAt, rev.UpdatedAt)
	}

	// Persisted and reloadable with identical digest.
	got, err := s.Get(rev.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Evidence.ReconcileDigest != want || got.Evidence.Reconcile.TotalNetDiff != -4.72 {
		t.Fatalf("reloaded evidence mismatch: %+v", got.Evidence)
	}
	if _, err := os.Stat(filepath.Join(dir, rev.ID+".json")); err != nil {
		t.Fatalf("review file missing: %v", err)
	}
}

func TestCreateValidation(t *testing.T) {
	s := New(t.TempDir(), "api")
	okEv := testEvidence("run-1", "tb-1", "NIFTY")
	long := strings.Repeat("x", maxTitleLen+1)
	cases := []struct {
		name string
		in   CreateInput
		ev   func() Evidence
		want string
	}{
		{"missing run", CreateInput{ImportID: "tb-1"}, func() Evidence { return okEv }, "run_id and import_id are required"},
		{"missing import", CreateInput{RunID: "run-1"}, func() Evidence { return okEv }, "run_id and import_id are required"},
		{"evidence mismatch", CreateInput{RunID: "run-2", ImportID: "tb-1"}, func() Evidence { return okEv }, "does not match"},
		{"empty symbol", CreateInput{RunID: "run-1", ImportID: "tb-1"}, func() Evidence {
			ev := okEv
			ev.Symbol = " "
			return ev
		}, "symbol is required"},
		{"missing version", CreateInput{RunID: "run-1", ImportID: "tb-1"}, func() Evidence {
			ev := okEv
			ev.Reconcile.Version = ""
			return ev
		}, "no reconciliation version"},
		{"long title", CreateInput{RunID: "run-1", ImportID: "tb-1", Title: long}, func() Evidence { return okEv }, "title must be at most"},
		{"long hypothesis", CreateInput{RunID: "run-1", ImportID: "tb-1", Hypothesis: strings.Repeat("h", maxTextLen+1)}, func() Evidence { return okEv }, "hypothesis must be at most"},
		{"long lesson", CreateInput{RunID: "run-1", ImportID: "tb-1", Lesson: strings.Repeat("l", maxTextLen+1)}, func() Evidence { return okEv }, "lesson must be at most"},
		{"long tag", CreateInput{RunID: "run-1", ImportID: "tb-1", Tags: []string{strings.Repeat("t", maxTagLen+1)}}, func() Evidence { return okEv }, "tags must be at most"},
		{"too many tags", CreateInput{RunID: "run-1", ImportID: "tb-1", Tags: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}}, func() Evidence { return okEv }, "at most 10 tags"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.Create(tc.in, tc.ev())
			if err == nil {
				t.Fatal("expected an error")
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tc.want)
			}
		})
	}
	if list, err := s.List(); err != nil || len(list) != 0 {
		t.Fatalf("invalid creates persisted something: list=%v err=%v", list, err)
	}
}

func TestUpdateBumpsRevisionAndPreservesEvidence(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, "api")
	t0 := time.Date(2026, 12, 22, 8, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return t0 }
	rev, err := s.Create(CreateInput{RunID: "run-1", ImportID: "tb-1", Hypothesis: "first"}, testEvidence("run-1", "tb-1", "NIFTY"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	digest := rev.Evidence.ReconcileDigest

	t1 := t0.Add(5 * time.Minute)
	s.now = func() time.Time { return t1 }
	updated, err := s.Update(rev.ID, UpdateParams{
		Title:      "  NIFTY ORB review ",
		Hypothesis: "breakout holds",
		Lesson:     "wait for retest",
		Tags:       []string{"orb", "ORB", " morning"},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Revision != 2 {
		t.Fatalf("revision = %d, want 2", updated.Revision)
	}
	if !updated.CreatedAt.Equal(t0) || !updated.UpdatedAt.Equal(t1) {
		t.Fatalf("timestamps = %v / %v", updated.CreatedAt, updated.UpdatedAt)
	}
	if updated.Title != "NIFTY ORB review" || updated.Lesson != "wait for retest" {
		t.Fatalf("notes = %q / %q", updated.Title, updated.Lesson)
	}
	if len(updated.Tags) != 2 || updated.Tags[0] != "orb" || updated.Tags[1] != "morning" {
		t.Fatalf("tags = %v", updated.Tags)
	}
	if updated.Evidence.ReconcileDigest != digest || updated.RunID != "run-1" || updated.ImportID != "tb-1" || updated.Symbol != "NIFTY" {
		t.Fatalf("evidence or identifiers changed on update: %+v", updated)
	}

	// A clock that moves backwards must not move UpdatedAt backwards.
	s.now = func() time.Time { return t0 }
	again, err := s.Update(rev.ID, UpdateParams{Title: "", Lesson: "final lesson"})
	if err != nil {
		t.Fatalf("second update: %v", err)
	}
	if again.Revision != 3 || !again.UpdatedAt.Equal(t1) {
		t.Fatalf("revision=%d updated=%v, want 3 / %v", again.Revision, again.UpdatedAt, t1)
	}
	if again.Title != "NIFTY execution review" {
		t.Fatalf("blank title did not fall back: %q", again.Title)
	}

	got, err := s.Get(rev.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Revision != 3 || got.Lesson != "final lesson" || got.Evidence.ReconcileDigest != digest {
		t.Fatalf("reloaded review = %+v", got)
	}
}

func TestUpdateValidationAndMissing(t *testing.T) {
	s := New(t.TempDir(), "api")
	if _, err := s.Update("not-a-review", UpdateParams{}); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid id err = %v, want ErrInvalidID", err)
	}
	missing := "rv-20260101T000000Z-deadbeef"
	if _, err := s.Update(missing, UpdateParams{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing err = %v, want ErrNotFound", err)
	}
	rev, err := s.Create(CreateInput{RunID: "run-1", ImportID: "tb-1"}, testEvidence("run-1", "tb-1", "NIFTY"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.Update(rev.ID, UpdateParams{Tags: []string{strings.Repeat("z", maxTagLen+1)}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("long tag err = %v, want ErrInvalid", err)
	}
	got, err := s.Get(rev.ID)
	if err != nil || got.Revision != 1 {
		t.Fatalf("failed update mutated the review: %+v err=%v", got, err)
	}
}

func TestListSummariesNewestFirst(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, "api")
	if list, err := s.List(); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty store list = %v, %v; want non-nil empty", list, err)
	}
	t0 := time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return t0 }
	first, err := s.Create(CreateInput{RunID: "run-1", ImportID: "tb-1", Title: "First"}, testEvidence("run-1", "tb-1", "NIFTY"))
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	s.now = func() time.Time { return t0.Add(time.Hour) }
	second, err := s.Create(CreateInput{RunID: "run-2", ImportID: "tb-2", Title: "Second", Lesson: "learned"}, testEvidence("run-2", "tb-2", "BANKNIFTY"))
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	// Update the older review; ordering stays by creation time.
	s.now = func() time.Time { return t0.Add(2 * time.Hour) }
	if _, err := s.Update(first.ID, UpdateParams{Title: "First edited"}); err != nil {
		t.Fatalf("update first: %v", err)
	}

	list, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("list order = %+v", list)
	}
	if list[0].Symbol != "BANKNIFTY" || !list[0].HasLesson || list[0].Revision != 1 || list[0].Matched != 1 {
		t.Fatalf("second summary = %+v", list[0])
	}
	if list[0].ReconcileVersion != fills.ReconcileVersion || !list[0].ChargesIncluded || list[0].TotalNetDiff != -4.72 {
		t.Fatalf("second summary reconcile fields = %+v", list[0])
	}
	if list[1].HasLesson || list[1].Revision != 2 || list[1].Title != "First edited" {
		t.Fatalf("first summary = %+v", list[1])
	}

	if err := s.Delete(first.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Get(first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted err = %v, want ErrNotFound", err)
	}
	if err := s.Delete(first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete again err = %v, want ErrNotFound", err)
	}
	if err := s.Delete("bad id"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("delete invalid id err = %v, want ErrInvalidID", err)
	}
	list, err = s.List()
	if err != nil || len(list) != 1 || list[0].ID != second.ID {
		t.Fatalf("list after delete = %+v, %v", list, err)
	}
}

func TestGetRejectsTamperedEvidence(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, "api")
	rev, err := s.Create(CreateInput{RunID: "run-1", ImportID: "tb-1"}, testEvidence("run-1", "tb-1", "NIFTY"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	path := filepath.Join(dir, rev.ID+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("unmarshal file: %v", err)
	}
	ev := onDisk["evidence"].(map[string]any)
	rec := ev["reconcile"].(map[string]any)
	rec["matched"] = 0
	tampered, err := json.MarshalIndent(onDisk, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, tampered, 0o644); err != nil {
		t.Fatalf("write tampered file: %v", err)
	}
	if _, err := s.Get(rev.ID); !errors.Is(err, ErrStore) {
		t.Fatalf("get tampered err = %v, want ErrStore", err)
	}
}

func TestGetInvalidID(t *testing.T) {
	s := New(t.TempDir(), "api")
	for _, id := range []string{"", "tb-20260101T000000Z-deadbeef", "../x", "rv-20260101T000000Z-DEADBEEF"} {
		if _, err := s.Get(id); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("get %q err = %v, want ErrInvalidID", id, err)
		}
	}
}

func TestCreateUsesInputActor(t *testing.T) {
	s := New(t.TempDir(), "api")
	rev, err := s.Create(CreateInput{RunID: "run-1", ImportID: "tb-1", Actor: " trader "}, testEvidence("run-1", "tb-1", "NIFTY"))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if rev.Actor != "trader" {
		t.Fatalf("actor = %q, want trader", rev.Actor)
	}
	fallback, err := s.Create(CreateInput{RunID: "run-1", ImportID: "tb-1"}, testEvidence("run-1", "tb-1", "NIFTY"))
	if err != nil {
		t.Fatalf("create fallback: %v", err)
	}
	if fallback.Actor != "api" {
		t.Fatalf("fallback actor = %q, want api", fallback.Actor)
	}
}
