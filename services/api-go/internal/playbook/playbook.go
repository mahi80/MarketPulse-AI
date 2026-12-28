// Package playbook holds the versioned registry that maps a regime vector to a
// bounded, pre-validated playbook (Adaptive Regime Engine §5, Phase 1).
//
// MVP guarantees:
//   - Selection is deterministic and read-only: it never edits strategies, risk
//     limits or kill-switch state.
//   - Every playbook is in alert / paper-proposal mode. Nothing here places orders.
//   - Any `uncertain` dimension, or a volatility spike, forces the defensive
//     default ("default to uncertainty").
//   - Bounds are maximums; a separate risk service may still veto any action.
package playbook

import (
	"fmt"
	"strings"
)

// RegistryVersion pins the registry contents; bump on any entry change.
const RegistryVersion = "pb-2026.12-v1"

// Playbook modes. Neither places live orders in the MVP.
const (
	ModePaperProposal = "paper-proposal"
	ModeAlertOnly     = "alert-only"
)

// Dimensions in canonical order.
var Dimensions = []string{"trend", "volatility", "participation", "event"}

// DimensionState is one dimension of the regime vector as seen by the selector.
type DimensionState struct {
	State      string
	Confidence float64
}

// Bounds are hard maximums for the playbook; size multiplier scales the base size.
type Bounds struct {
	MaxQty            int     `json:"max_qty"`
	SizeMultiplier    float64 `json:"size_multiplier"`
	StopMultiple      float64 `json:"stop_multiple"`
	EntryCutoffIST    string  `json:"entry_cutoff_ist"`
	MaxHoldingMinutes int     `json:"max_holding_minutes"`
}

// Rule requires one dimension to be in one of `States` with at least `MinConfidence`.
type Rule struct {
	Dimension     string   `json:"dimension"`
	States        []string `json:"states"`
	MinConfidence float64  `json:"min_confidence"`
}

type Playbook struct {
	ID       string   `json:"id"`
	Version  string   `json:"version"`
	Name     string   `json:"name"`
	Mode     string   `json:"mode"`
	Priority int      `json:"priority"`
	Strategy string   `json:"strategy"`
	Summary  string   `json:"summary"`
	Rules    []Rule   `json:"rules"`
	Controls []string `json:"controls"`
	Bounds   Bounds   `json:"bounds"`
	// Fallback marks the defensive default playbook.
	Fallback bool `json:"fallback"`
}

// Selection is the outcome of matching a regime vector against the registry.
type Selection struct {
	RegistryVersion   string   `json:"registry_version"`
	Playbook          Playbook `json:"playbook"`
	Mode              string   `json:"mode"`
	Fallback          bool     `json:"fallback"`
	MatchedConfidence float64  `json:"matched_confidence"`
	Rationale         string   `json:"rationale"`
}

type Registry struct {
	Version   string
	playbooks []Playbook
}

func defensivePlaybook() Playbook {
	return Playbook{
		ID:       "defensive-default",
		Version:  "1",
		Name:     "Defensive default",
		Mode:     ModeAlertOnly,
		Priority: 0,
		Strategy: "stand_aside",
		Summary:  "Alerts only, no proposals. Used when the regime is uncertain or risk is spiking.",
		Controls: []string{"alerts only", "no new risk proposals", "wait for a confirmed regime"},
		Fallback: true,
	}
}

// Default returns the pinned registry. Entries are illustrative and not advice.
func Default() *Registry {
	return &Registry{
		Version: RegistryVersion,
		playbooks: []Playbook{
			{
				ID:       "momentum-breakout",
				Version:  "1",
				Name:     "Momentum / breakout",
				Mode:     ModePaperProposal,
				Priority: 30,
				Strategy: "momentum_breakout",
				Summary:  "Directional continuation in a trending, normal-volatility market with healthy participation.",
				Rules: []Rule{
					{Dimension: "trend", States: []string{"trend-up", "trend-down"}, MinConfidence: 0.55},
					{Dimension: "volatility", States: []string{"normal"}, MinConfidence: 0.55},
					{Dimension: "participation", States: []string{"normal", "heavy"}, MinConfidence: 0.55},
					{Dimension: "event", States: []string{"normal"}, MinConfidence: 0.55},
				},
				Controls: []string{"enter only after the opening range is set", "trailing stop", "no fresh entries after cutoff", "no overnight carry"},
				Bounds: Bounds{
					MaxQty: 150, SizeMultiplier: 1.0, StopMultiple: 1.5,
					EntryCutoffIST: "15:00", MaxHoldingMinutes: 240,
				},
			},
			{
				ID:       "expiry-session",
				Version:  "1",
				Name:     "Expiry-day session",
				Mode:     ModePaperProposal,
				Priority: 28,
				Strategy: "expiry_session",
				Summary:  "Expiry-day playbook: session-aware cut-offs and no overnight carry.",
				Rules: []Rule{
					{Dimension: "event", States: []string{"event-day"}, MinConfidence: 0.55},
					{Dimension: "volatility", States: []string{"low", "normal"}, MinConfidence: 0.55},
				},
				Controls: []string{"no overnight carry", "flat before the close", "reduced size", "session-aware entry cutoff"},
				Bounds: Bounds{
					MaxQty: 75, SizeMultiplier: 0.75, StopMultiple: 1.5,
					EntryCutoffIST: "14:30", MaxHoldingMinutes: 90,
				},
			},
			{
				ID:       "event-reduced",
				Version:  "1",
				Name:     "Event reduced-risk",
				Mode:     ModePaperProposal,
				Priority: 26,
				Strategy: "event_reduced",
				Summary:  "Around expiry and event sessions: reduced size, defined-risk only, wider stops, standing aside permitted.",
				Rules: []Rule{
					{Dimension: "event", States: []string{"pre-event", "post-event"}, MinConfidence: 0.55},
				},
				Controls: []string{"defined-risk only", "reduced size", "wider stops", "standing aside permitted"},
				Bounds: Bounds{
					MaxQty: 75, SizeMultiplier: 0.5, StopMultiple: 2.0,
					EntryCutoffIST: "14:00", MaxHoldingMinutes: 120,
				},
			},
			{
				ID:       "vol-defined-risk",
				Version:  "1",
				Name:     "Defined-risk volatility",
				Mode:     ModePaperProposal,
				Priority: 22,
				Strategy: "defined_risk_vol",
				Summary:  "Elevated volatility: capped size and defined payoff only.",
				Rules: []Rule{
					{Dimension: "volatility", States: []string{"elevated"}, MinConfidence: 0.55},
					{Dimension: "participation", States: []string{"normal", "heavy"}, MinConfidence: 0.55},
					{Dimension: "event", States: []string{"normal"}, MinConfidence: 0.55},
				},
				Controls: []string{"defined-risk structures only", "capped size", "no averaging down"},
				Bounds: Bounds{
					MaxQty: 75, SizeMultiplier: 0.5, StopMultiple: 2.0,
					EntryCutoffIST: "14:30", MaxHoldingMinutes: 120,
				},
			},
			{
				ID:       "mean-reversion",
				Version:  "1",
				Name:     "Mean reversion",
				Mode:     ModePaperProposal,
				Priority: 20,
				Strategy: "mean_reversion",
				Summary:  "Range-bound market with normal-or-low volatility: fade extremes with tighter targets.",
				Rules: []Rule{
					{Dimension: "trend", States: []string{"range"}, MinConfidence: 0.55},
					{Dimension: "volatility", States: []string{"low", "normal"}, MinConfidence: 0.55},
					{Dimension: "participation", States: []string{"thin", "normal"}, MinConfidence: 0.55},
					{Dimension: "event", States: []string{"normal"}, MinConfidence: 0.55},
				},
				Controls: []string{"tighter targets", "stricter stop-out", "no adds against the range"},
				Bounds: Bounds{
					MaxQty: 75, SizeMultiplier: 0.75, StopMultiple: 1.0,
					EntryCutoffIST: "14:30", MaxHoldingMinutes: 120,
				},
			},
			defensivePlaybook(),
		},
	}
}

// Playbooks returns a copy of the registered playbooks in priority order.
func (r *Registry) Playbooks() []Playbook {
	out := make([]Playbook, len(r.playbooks))
	copy(out, r.playbooks)
	return out
}

func (Playbook) matches(rules []Rule, states map[string]DimensionState) (bool, string) {
	var parts []string
	for _, rule := range rules {
		ds, ok := states[rule.Dimension]
		if !ok || !contains(rule.States, ds.State) || ds.Confidence < rule.MinConfidence {
			return false, ""
		}
		parts = append(parts, fmt.Sprintf("%s=%s (%.2f)", rule.Dimension, ds.State, ds.Confidence))
	}
	return true, strings.Join(parts, ", ")
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Select maps a regime vector to the highest-scoring matching playbook.
// Forced defensive cases: any dimension missing or `uncertain`, or a
// volatility `spike`. If no playbook matches, the defensive default is returned.
func (r *Registry) Select(states map[string]DimensionState) Selection {
	defensive := defensivePlaybook()
	fallback := func(rationale string) Selection {
		return Selection{
			RegistryVersion: r.Version,
			Playbook:        defensive,
			Mode:            defensive.Mode,
			Fallback:        true,
			Rationale:       rationale,
		}
	}

	var uncertainParts []string
	for _, dim := range Dimensions {
		ds, ok := states[dim]
		if !ok || ds.State == "" || ds.State == "uncertain" {
			uncertainParts = append(uncertainParts, fmt.Sprintf("%s=uncertain (%.2f)", dim, ds.Confidence))
		}
	}
	if len(uncertainParts) > 0 {
		return fallback("defensive default: uncertain dimension(s): " + strings.Join(uncertainParts, ", "))
	}
	if vol := states["volatility"]; vol.State == "spike" {
		return fallback(fmt.Sprintf("defensive default: volatility spike (%.2f)", vol.Confidence))
	}

	var best *Selection
	for _, p := range r.playbooks {
		if p.Fallback || len(p.Rules) == 0 {
			continue
		}
		ok, detail := p.matches(p.Rules, states)
		if !ok {
			continue
		}
		cand := Selection{
			RegistryVersion:   r.Version,
			Playbook:          p,
			Mode:              p.Mode,
			Fallback:          false,
			MatchedConfidence: p.averageConfidence(states),
			Rationale:         "matched " + detail,
		}
		if best == nil ||
			cand.MatchedConfidence > best.MatchedConfidence+1e-12 ||
			(cand.MatchedConfidence-best.MatchedConfidence <= 1e-12 && cand.Playbook.Priority > best.Playbook.Priority) {
			c := cand
			best = &c
		}
	}
	if best != nil {
		return *best
	}
	return fallback("defensive default: no playbook matched the regime vector")
}

func (p Playbook) averageConfidence(states map[string]DimensionState) float64 {
	sum := 0.0
	for _, rule := range p.Rules {
		sum += states[rule.Dimension].Confidence
	}
	if len(p.Rules) == 0 {
		return 0
	}
	return sum / float64(len(p.Rules))
}
