package playbook

import (
	"strings"
	"testing"
)

func states(trend, vol, part, event string) map[string]DimensionState {
	return map[string]DimensionState{
		"trend":         {State: trend, Confidence: 0.8},
		"volatility":    {State: vol, Confidence: 0.8},
		"participation": {State: part, Confidence: 0.8},
		"event":         {State: event, Confidence: 0.8},
	}
}

func TestDefaultRegistryIsPinnedAndOrdered(t *testing.T) {
	r := Default()
	if r.Version != RegistryVersion {
		t.Fatalf("version = %q", r.Version)
	}
	pbs := r.Playbooks()
	if len(pbs) != 6 {
		t.Fatalf("want 6 playbooks, got %d", len(pbs))
	}
	for i := 1; i < len(pbs); i++ {
		if pbs[i].Priority > pbs[i-1].Priority {
			t.Fatalf("playbooks not in priority order: %s before %s", pbs[i-1].ID, pbs[i].ID)
		}
	}
	for _, p := range pbs {
		if p.Version == "" {
			t.Fatalf("playbook %s has no version", p.ID)
		}
		if p.Mode != ModePaperProposal && p.Mode != ModeAlertOnly {
			t.Fatalf("playbook %s has unexpected mode %q", p.ID, p.Mode)
		}
		if !p.Fallback && len(p.Rules) == 0 {
			t.Fatalf("playbook %s has no rules", p.ID)
		}
		// Copy safety: mutating the returned slice must not affect the registry.
		pbs[0].ID = "mutated"
	}
	if r.Playbooks()[0].ID == "mutated" {
		t.Fatal("Playbooks must return a copy")
	}
}

func TestSelectMomentumInTrendingNormalMarket(t *testing.T) {
	r := Default()
	sel := r.Select(states("trend-up", "normal", "heavy", "normal"))
	if sel.Playbook.ID != "momentum-breakout" {
		t.Fatalf("got %s (%s)", sel.Playbook.ID, sel.Rationale)
	}
	if sel.Fallback || sel.Mode != ModePaperProposal {
		t.Fatalf("unexpected selection: %+v", sel)
	}
	if sel.Playbook.Bounds.MaxQty != 150 || sel.RegistryVersion != RegistryVersion {
		t.Fatalf("unexpected selection details: %+v", sel)
	}
	if !strings.Contains(sel.Rationale, "trend=trend-up") {
		t.Fatalf("rationale missing evidence: %s", sel.Rationale)
	}
}

func TestSelectMeanReversionInRangeLowVol(t *testing.T) {
	sel := Default().Select(states("range", "low", "thin", "normal"))
	if sel.Playbook.ID != "mean-reversion" {
		t.Fatalf("got %s (%s)", sel.Playbook.ID, sel.Rationale)
	}
}

func TestSelectExpiryAndEventPlaybooks(t *testing.T) {
	r := Default()
	sel := r.Select(states("range", "normal", "normal", "event-day"))
	if sel.Playbook.ID != "expiry-session" {
		t.Fatalf("event-day: got %s (%s)", sel.Playbook.ID, sel.Rationale)
	}
	sel = r.Select(states("trend-up", "normal", "normal", "pre-event"))
	if sel.Playbook.ID != "event-reduced" {
		t.Fatalf("pre-event: got %s (%s)", sel.Playbook.ID, sel.Rationale)
	}
}

func TestSelectDefinedRiskVolOnElevated(t *testing.T) {
	sel := Default().Select(states("trend-up", "elevated", "normal", "normal"))
	if sel.Playbook.ID != "vol-defined-risk" {
		t.Fatalf("got %s (%s)", sel.Playbook.ID, sel.Rationale)
	}
}

func TestAnyUncertainDimensionForcesDefensive(t *testing.T) {
	r := Default()
	// Everything looks like momentum except an uncertain trend.
	st := states("uncertain", "normal", "heavy", "normal")
	sel := r.Select(st)
	if sel.Playbook.ID != "defensive-default" || !sel.Fallback || sel.Mode != ModeAlertOnly {
		t.Fatalf("unexpected selection: %+v", sel)
	}
	if !strings.Contains(sel.Rationale, "trend=uncertain") {
		t.Fatalf("rationale = %s", sel.Rationale)
	}
	if sel.Playbook.Bounds.MaxQty != 0 || sel.Playbook.Bounds.SizeMultiplier != 0 {
		t.Fatalf("defensive playbook must not carry size: %+v", sel.Playbook.Bounds)
	}

	// Missing dimension counts as uncertain.
	m := states("trend-up", "normal", "heavy", "normal")
	delete(m, "event")
	if sel := r.Select(m); sel.Playbook.ID != "defensive-default" {
		t.Fatalf("missing dim: got %s", sel.Playbook.ID)
	}
}

func TestVolatilitySpikeForcesDefensiveEvenIfTrendIsClear(t *testing.T) {
	sel := Default().Select(states("trend-up", "spike", "heavy", "normal"))
	if sel.Playbook.ID != "defensive-default" || !sel.Fallback {
		t.Fatalf("got %s (%s)", sel.Playbook.ID, sel.Rationale)
	}
	if !strings.Contains(sel.Rationale, "spike") {
		t.Fatalf("rationale = %s", sel.Rationale)
	}
}

func TestNoMatchFallsBackToDefensive(t *testing.T) {
	// Confident states but a combination no playbook covers: thin participation
	// with a strong trend and normal vol (no breakout rule for thin volume).
	sel := Default().Select(states("trend-up", "normal", "thin", "normal"))
	if sel.Playbook.ID != "defensive-default" || !sel.Fallback {
		t.Fatalf("got %s (%s)", sel.Playbook.ID, sel.Rationale)
	}
	if !strings.Contains(sel.Rationale, "no playbook matched") {
		t.Fatalf("rationale = %s", sel.Rationale)
	}
}

func TestLowConfidenceRuleDoesNotMatch(t *testing.T) {
	st := states("trend-up", "normal", "normal", "normal")
	for k, v := range st {
		v.Confidence = 0.54
		st[k] = v
	}
	sel := Default().Select(st)
	if sel.Playbook.ID != "defensive-default" {
		t.Fatalf("low confidence should not match: got %s", sel.Playbook.ID)
	}
}

func TestUncertainBeatsSpikeRationale(t *testing.T) {
	// Both uncertain trend and spike vol: defensive with the uncertain rationale.
	sel := Default().Select(states("uncertain", "spike", "normal", "normal"))
	if !sel.Fallback || !strings.Contains(sel.Rationale, "uncertain") {
		t.Fatalf("unexpected: %+v", sel)
	}
}
