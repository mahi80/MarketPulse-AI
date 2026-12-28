package watchlists

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCreateNormalizesAndPersists(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, "api")
	at := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return at }

	wl, err := s.Create(CreateInput{
		Name:        "  F&O Focus  ",
		Description: "  liquid index names ",
		Symbols:     []string{" reliance ", "NIFTY", "reliance", "", "banknifty"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !idRe.MatchString(wl.ID) {
		t.Fatalf("id %q does not match watchlist id pattern", wl.ID)
	}
	if wl.Revision != 1 || wl.Actor != "api" {
		t.Fatalf("revision=%d actor=%q, want 1 / api", wl.Revision, wl.Actor)
	}
	if wl.Name != "F&O Focus" || wl.Description != "liquid index names" {
		t.Fatalf("name=%q desc=%q", wl.Name, wl.Description)
	}
	wantSyms := []string{"RELIANCE", "NIFTY", "BANKNIFTY"}
	if len(wl.Symbols) != len(wantSyms) {
		t.Fatalf("symbols=%v, want %v", wl.Symbols, wantSyms)
	}
	for i, want := range wantSyms {
		if wl.Symbols[i] != want {
			t.Fatalf("symbols=%v, want %v", wl.Symbols, wantSyms)
		}
	}
	if !wl.CreatedAt.Equal(at) || !wl.UpdatedAt.Equal(at) {
		t.Fatalf("timestamps = %v / %v", wl.CreatedAt, wl.UpdatedAt)
	}

	got, err := s.Get(wl.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != wl.Name || len(got.Symbols) != 3 {
		t.Fatalf("reloaded mismatch: %+v", got)
	}
}

func TestCreateUsesInputActor(t *testing.T) {
	s := New(t.TempDir(), "api")
	wl, err := s.Create(CreateInput{Name: "Main", Symbols: []string{"NIFTY"}, Actor: "trader"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if wl.Actor != "trader" {
		t.Fatalf("actor=%q, want trader", wl.Actor)
	}
}

func TestCreateValidation(t *testing.T) {
	s := New(t.TempDir(), "api")
	longName := strings.Repeat("x", maxNameLen+1)
	longDesc := strings.Repeat("y", maxDescriptionLen+1)
	many := make([]string, maxSymbols+1)
	for i := range many {
		many[i] = "SYM" + string(rune('A'+i%26)) + strings.Repeat("A", i/26+1)
	}
	cases := []struct {
		name string
		in   CreateInput
	}{
		{"missing name", CreateInput{Symbols: []string{"NIFTY"}}},
		{"blank name", CreateInput{Name: "   "}},
		{"long name", CreateInput{Name: longName}},
		{"long description", CreateInput{Name: "Main", Description: longDesc}},
		{"invalid symbol", CreateInput{Name: "Main", Symbols: []string{"BAD/SYM"}}},
		{"too many symbols", CreateInput{Name: "Main", Symbols: many}},
	}
	for _, tc := range cases {
		if _, err := s.Create(tc.in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err=%v, want ErrInvalid", tc.name, err)
		}
	}
}

func TestUpdateBumpsRevisionAndPreservesOmitted(t *testing.T) {
	s := New(t.TempDir(), "api")
	t0 := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return t0 }
	wl, err := s.Create(CreateInput{Name: "Main", Description: "first", Symbols: []string{"NIFTY", "TCS"}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Empty name and nil symbols keep existing values; description replaces.
	t1 := t0.Add(time.Hour)
	s.now = func() time.Time { return t1 }
	got, err := s.Update(wl.ID, UpdateParams{Description: "  second  "})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if got.Name != "Main" || got.Description != "second" || len(got.Symbols) != 2 {
		t.Fatalf("update mismatch: %+v", got)
	}
	if got.Revision != 2 || !got.UpdatedAt.Equal(t1) || !got.CreatedAt.Equal(t0) {
		t.Fatalf("revision/timestamps = %d %v %v", got.Revision, got.UpdatedAt, got.CreatedAt)
	}

	// Explicit empty symbols clears the list; name rename applies.
	got, err = s.Update(wl.ID, UpdateParams{Name: "Renamed", Description: "", Symbols: []string{}})
	if err != nil {
		t.Fatalf("update clear: %v", err)
	}
	if got.Name != "Renamed" || got.Description != "" || got.Symbols != nil {
		t.Fatalf("clear mismatch: %+v", got)
	}
	if got.Revision != 3 {
		t.Fatalf("revision=%d, want 3", got.Revision)
	}
}

func TestUpdateErrorsAndDelete(t *testing.T) {
	s := New(t.TempDir(), "api")
	if _, err := s.Get("wl-bad"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("get bad id err=%v", err)
	}
	if _, err := s.Get("wl-20261228T093000Z-00000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get missing err=%v", err)
	}
	wl, err := s.Create(CreateInput{Name: "Main"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.Update(wl.ID, UpdateParams{Symbols: []string{"bad/sym"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("update invalid symbol err=%v", err)
	}
	if err := s.Delete(wl.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := s.Delete(wl.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice err=%v", err)
	}
}

func TestListSortsByName(t *testing.T) {
	s := New(t.TempDir(), "api")
	t0 := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return t0 }
	for _, n := range []string{"zeta", "Alpha", "beta"} {
		if _, err := s.Create(CreateInput{Name: n}); err != nil {
			t.Fatalf("create %s: %v", n, err)
		}
	}
	list, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 3 || list[0].Name != "Alpha" || list[1].Name != "beta" || list[2].Name != "zeta" {
		t.Fatalf("list order = %+v", list)
	}
}

func TestListMissingDirIsEmpty(t *testing.T) {
	s := New(t.TempDir()+"/nope", "api")
	list, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("list = %+v, want empty", list)
	}
}
