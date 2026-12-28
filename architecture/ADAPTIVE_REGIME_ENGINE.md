# Adaptive Regime Engine — Bounded Auto-Evolution Architecture

> **Status:** Proposed architecture; illustrative regimes and playbooks require backtesting and validation before use.
> **Implementation constraint:** Go + Rust production stack; deterministic services own regime state and calculations; LLM agents may explain or propose but never mutate live behaviour.
> **Relationship to other documents:** Complements `MACRO_MICRO_ADAPTIVE_INTELLIGENCE_ENGINE.md` (signal interpretation) and `TECHNICAL_BLUEPRINT.md` (service boundaries). The Macro–Micro engine *describes* conditions; this document defines how the system *adapts* to them within hard safety bounds.
> **Core principle:** The fast loop selects among pre-validated playbooks and bounded parameters. The slow loop proposes, tests and promotes improvements. Nothing rewrites live behaviour without evaluation, versioning and a gate.

---

## 1. Objective

MarketPulse's agent should adapt continuously to changing market conditions — macro events (policy, inflation, global risk) and micro events (open interest, implied volatility, volume, order flow, expiry mechanics) — without ever becoming an uncontrolled, self-modifying trading system.

"Auto-evolve" is therefore implemented as **two separate loops**:

- **Fast loop (live, bounded):** detect the current regime and switch the active playbook and bounded sizing parameters in real time. No code, strategy logic or risk limit changes.
- **Slow loop (offline, gated):** observe outcomes, detect decay, propose new strategies or parameters, validate them out-of-sample, run them in shadow and paper mode, and promote only through a formal gate with automatic rollback.

This gives genuine adaptation — regime-aware behaviour that changes with the market — while preserving auditability, reproducibility and regulatory defensibility.

---

## 2. Two-loop architecture

```
          MACRO (RBI/CPI/Fed/FII/budget/global cues)
          MICRO (OI shifts, IV spikes, volume, order flow, expiry)
                       │
                       ▼
            ┌─────────────────────┐
            │   REGIME ENGINE     │  → regime state + confidence
            │  deterministic,     │    (dimensions, not one label)
            │  versioned          │
            └─────────┬───────────┘
                      ▼
            ┌─────────────────────┐
            │  PLAYBOOK REGISTRY  │  approved playbook versions
            │  strategy ↔ regime  │  mapped to each regime state
            └─────────┬───────────┘
                      ▼
   ┌───────────── FAST LOOP (seconds–minutes) ───────────┐
   │ switch playbook · adjust size within bounds ·       │
   │ alerts · stand aside on event regimes · kill switch │
   │ never edits code, strategies or risk limits         │
   └─────────────────────────────────────────────────────┘
                      │ all decisions + outcomes logged
                      ▼
   ┌──────────── SLOW LOOP (days–weeks, gated) ──────────┐
   │ drift detection → hypothesis/proposal → backtest    │
   │ with Indian costs → walk-forward → holdout →        │
   │ shadow → paper → promotion gate → canary live →     │
   │ automatic rollback on divergence                    │
   └─────────────────────────────────────────────────────┘
```

Both loops write to the same immutable audit log. Every live decision references the exact regime state snapshot, playbook version and evidence used at decision time.

---

## 3. Signal inputs

### 3.1 Macro inputs (scheduled and unscheduled)

- Monetary policy decisions, minutes and commentary; liquidity and rate context.
- CPI, IIP, GDP, fiscal data and policy announcements; budget and taxation events.
- Global risk cues: US Fed actions, US yields, dollar index, crude, Asian markets, global volatility indices.
- Institutional flows (FII/DII) and primary-market activity where licensed data is available.
- Earnings calendar and corporate events for index-heavy constituents.

Every macro input must carry **first-publication timestamps and revision status**. Revised historical data must never be used as if it were known at the time (point-in-time correctness).

### 3.2 Micro inputs (market-derived, intraday)

- Price structure: trend, gap, range expansion/contraction, opening range, VWAP position.
- Volatility: realized volatility, India VIX, IV level and IV–RV premium, skew, term structure.
- Derivatives positioning: change in OI by strike/side, PCR, max-pain context, net gamma exposure (GEX) sign/regime, futures basis.
- Participation: volume vs baseline, breadth (advance/decline), sector leadership, block/large prints where licensed.
- Order-flow and microstructure features where licensed data permits.
- Calendar mechanics: weekly expiry day (NSE Tuesday, BSE Thursday), monthly expiry, holiday-adjacent sessions, event-day sessions.

### 3.3 Signal separation rule

Independent signals — macro, positioning, sentiment, volatility — must be computed and stored separately before combination. A single composite score may be produced only after component-level validation; components must not be double-counted as independent confirmation.

---

## 4. Regime taxonomy

A regime is **not** one label. It is a vector of dimensions, each with a state, a confidence value, a timestamp and the evidence used.

| Dimension | Candidate states | Example indicators |
|---|---|---|
| Trend | trend-up · trend-down · range · uncertain | EMA structure, slope, ADX-style measures, higher-highs/lower-lows |
| Volatility | low · normal · elevated · spike | realized vol percentile, VIX level/change, IV–RV premium |
| Event proximity | normal · pre-event · event-day · post-event | economic calendar, expiry calendar, earnings calendar |
| Participation | thin · normal · heavy | volume vs baseline, breadth, sector dispersion |
| Positioning | balanced · call-heavy · put-heavy · stretched | OI changes, PCR extremes, GEX sign, skew |
| Risk tone | risk-on · neutral · risk-off | gap direction, VIX spike, global cues, flow data |

Rules for the regime engine:

1. **Default to uncertainty.** Low-confidence states resolve to `uncertain`, which maps to the defensive playbook, not an aggressive one.
2. **Hysteresis and minimum dwell time** prevent flip-flopping between regimes on noisy ticks.
3. **Every state change is an event** with an evidence snapshot, logged immutably.
4. **Regime definitions are versioned** like code and can only change through the slow-loop promotion gate.
5. The engine is deterministic given inputs and version — no LLM in the regime computation path.

---

## 5. Playbook registry

A playbook is a versioned, pre-validated strategy bundle bound to one or more regime states. Each playbook entry records:

- Regime conditions it applies to (with acceptable confidence range).
- Strategy specification and instrument scope (NIFTY, BANKNIFTY, cash equities; later others).
- Bounded parameter ranges (max lots, stop multiple, entry cut-off times, max holding period).
- Hard risk envelope: daily loss cap, per-trade risk, exposure limits — enforced by the independent Deterministic Risk Service, not by the playbook.
- Required data entitlements and validation status.
- Lifecycle status: `proposed → backtested → shadow → paper → candidate → live → deprecated`.

Illustrative mapping (examples only — not validated strategies, not advice):

| Regime state | Illustrative playbook | Illustrative controls |
|---|---|---|
| Trend-up/down + normal vol | momentum / breakout playbook | standard size, trailing stop |
| Range + normal vol | mean-reversion playbook | tighter targets, stricter stop-out |
| Elevated IV + low realized vol | defined-risk volatility playbook | capped size, defined payoff only |
| Event-day / pre-event | event playbook: reduced size, defined-risk only, or stand aside | entry cut-offs, wider stops |
| Risk-off / VIX spike | defensive: no new risk or minimal size | flat-before-event option |
| Expiry-day | expiry-specific playbook | session-aware cut-offs, no overnight carry |
| Uncertain (low confidence) | defensive default | alerts only, no proposals |

The risk service retains **veto** over every playbook action regardless of regime confidence. A playbook can narrow the risk envelope; it can never widen it.

---

## 6. Fast loop — real-time bounded adaptation

At each evaluation tick the engine:

1. Computes the current regime vector from Macro–Micro signals (Rust compute service).
2. Looks up the highest-confidence matching playbook version in the registry.
3. Applies the playbook's bounded parameters (within pre-approved limits) and emits a regime/playbook event.
4. Notifies the orchestration layer: in the MVP this drives **alerts, workbench state and paper proposals**; in a later, separately approved release it can drive approval-based order proposals within the existing Trading Agent release gates.

Hard limits on the fast loop:

- It cannot create, edit or retire strategies; it only selects among registered versions.
- It cannot exceed parameter bounds or the Deterministic Risk Service envelope.
- It cannot change risk limits, kill-switch state or approval policy.
- It cannot act on stale or unvalidated data; missing data ⇒ `uncertain` ⇒ defensive.
- It cannot execute live orders in the MVP (order execution is gated separately by the Trading Agent T0–T6 process).

---

## 7. Slow loop — governed evolution

The slow loop is how the system actually *evolves*. It runs offline, never mid-session.

### 7.1 Pipeline

1. **Outcome capture.** Every fast-loop decision is stored with its regime snapshot, playbook version and realised outcome (paper or live), including fees, taxes and slippage attribution.
2. **Drift and decay detection.** Rolling statistics compare live/paper outcomes against the playbook's backtest expectations: performance decay, hit-rate collapse, calibration drift, regime-frequency shift, cost drift.
3. **Proposal generation.** Three proposal classes may be generated (by research agents or analysts):
   - parameter tweaks inside a playbook's allowed range;
   - new playbook proposals with a written hypothesis and evidence;
   - regime-definition or feature changes.
4. **Offline validation.** Point-in-time datasets, full Indian cost model (STT, stamp duty, exchange charges, GST, SEBI fees, slippage, lot sizes, contract changes), walk-forward testing, held-out out-of-sample periods, baseline comparison, multiple-testing corrections.
5. **Shadow mode.** The candidate runs silently alongside the live playbook on live data; predictions and hypothetical outcomes are recorded but never acted on.
6. **Paper mode.** Simulated order lifecycle with realistic fills, partial fills, rejections and reconciliation.
7. **Promotion gate.** Formal decision (human at first; later automated only for the narrowest change class) with stored evaluation report and explicit version bump.
8. **Canary live.** Small size, limited instruments, monitored against pre-registered acceptance metrics.
9. **Automatic rollback.** Breach of divergence, drawdown or calibration thresholds reverts to the previous version without manual intervention.

### 7.2 Promotion tiers

| Change class | Examples | Minimum gate |
|---|---|---|
| Parameter tweak within bounds | stop multiple, size multiplier inside pre-approved range | offline validation + shadow + approval (auto-promotable later) + canary |
| Playbook retirement / disable | decay detected | drift evidence + approval |
| New / rewritten playbook | new strategy logic | offline validation + walk-forward + shadow + paper + human sign-off |
| Regime definition or feature change | thresholds, new indicator, new dimension | human sign-off + re-validation of all dependent playbooks |
| Risk limits or policy | daily loss cap, exposure, approval policy | never auto-promoted; owner/compliance only |
| Learned model influencing live decisions | any ML component in selection or sizing | full versioned release, evaluation report, human sign-off |

No proposal can skip gates because it is "obviously better." Proposals that fail validation are kept as documented negative results.

### 7.3 Reproducibility requirements

Every promoted version must record: dataset versions and manifests, code/commit identifier, model version and seed, configuration, evaluation report, approver identity, timestamp and rollback target. Given the same inputs and version, the engine must reproduce the same decisions.

---

## 8. Go / Rust implementation split

### Go control plane

- Economic/event calendar service and session calendar (IST clock, exchange holidays, expiry days).
- Regime state store, versioned playbook registry and active-version pinning.
- Fast-loop orchestration, alerts and omnichannel dispatch integration.
- Slow-loop workflow: proposal lifecycle, shadow/paper/canary state machines, approval capture, audit events.
- Hard policy enforcement: bounds, kill switch, promotion gate permissions.

### Rust compute plane

- Feature computation from ticks, bars and option-chain snapshots: realized volatility, IV–RV premium, OI deltas, GEX, breadth, regime features.
- Deterministic regime classifier (rules and statistical models first; HMM/change-point candidates later — each replaces or augments the baseline only through the promotion gate).
- Backtest/replay engine with the Indian cost model, walk-forward harness and event-study tooling.
- Drift statistics and evaluation metrics.
- Later, JEPA/world-model research artifacts only after feasibility approval, and only via the same promotion pipeline.

Consistent with `AGENTIC_SYSTEM_ARCHITECTURE.md`: specialist agents (Macro Intelligence, Derivatives Intelligence, Sentiment & Regime, Quant Research) may interpret evidence and draft proposals, but they call deterministic tools through the Go tool gateway and never write regime state, playbook versions or limits directly.

### Storage

| Store | Data |
|---|---|
| PostgreSQL | Regime states, playbook versions, proposals, evaluations metadata, approvals, audit references |
| Object storage (Parquet + manifests) | Feature/signal history, tick and bar archives, dataset snapshots, evaluation reports, model artifacts |
| Redis | Ephemeral live state, locks, rate-limit counters — never a source of truth |

---

## 9. Evaluation and acceptance metrics

- **Regime engine:** detection delay, false-alarm rate, regime stability (average dwell time), calibration of stated confidence, agreement with independent labelling.
- **Playbooks:** post-cost risk-adjusted performance per regime, drawdown, turnover and cost attribution, live-vs-backtest divergence, paper/live divergence.
- **Slow loop:** proposal acceptance rate, time from drift detection to rollback, number of rollbacks, share of promotions that survive 30/90 days.
- **System:** 100% of decisions traceable to regime snapshot + playbook version + evidence; zero unapproved live-behaviour changes; every rollback reproducible.

---

## 10. Failure modes and controls

| Failure mode | Control |
|---|---|
| Regime misclassification | confidence threshold, hysteresis, `uncertain` ⇒ defensive default |
| Regime flip-flop on noisy data | minimum dwell time, debounced state transitions |
| Stale or missing data | freshness checks; stale data forces `uncertain` |
| Event calendar wrong/missing | cross-source calendar verification; fail-safe to defensive mode |
| Overfitting to recent regime | walk-forward + held-out tests, multiple-testing corrections, minimum evidence windows |
| Concept drift | rolling divergence monitors trigger proposals and canary/rollback |
| Feedback loops (agent influencing own input) | decision logs and outcomes kept separate from market features |
| Poor promotion decision | tiered gates, canary size caps, automatic rollback, stored negative results |
| Exchange/broker outage | exchange-aware state, no new risk until healthy, reconciliation-first |

---

## 11. Regulatory and safety boundaries

- No uncontrolled online self-modification of models, strategies or limits — consistent with the repository's research governance principles.
- The engine's user-facing outputs remain analytics and research context in the MVP; any suggestion of personalised advice or execution follows the existing compliance gates (`README.md` §10–11, RA/IA assessment).
- If live execution is ever enabled for eligible playbooks, it must pass the Trading Agent T0–T6 gates; regime and playbook assignments for any executed order must be frozen and auditable (decision-time snapshot), supporting explainability and exchange/broker requirements.
- Every customer-facing regime explanation must distinguish observed facts, computed estimates and hypotheses with uncertainty; no probability-of-profit claims.
- Regime data and derived features are subject to data-vendor entitlement rules (see `README.md` §10).

---

## 12. Phased delivery

| Phase | Scope | Exit criteria |
|---|---|---|
| Phase 1 — MVP (aligns with execution plan Days 11–60) | Event calendar; 4–6 regime dimensions; regime state visible in the workbench; 2–4 playbooks in alert/paper-proposal mode only | Reproducible regime snapshots; golden tests; usable regime/alert quality in pilot |
| Phase 2 — Learning loop foundation (Days 61–180) | Drift detection, offline evaluation harness, shadow-mode proposals, paper trading integration | Proposals reproducibly evaluated; drift alerts working; first shadow→paper promotion |
| Phase 3 — Governed adaptation | Bounded auto-promotion for parameter tweaks inside pre-approved ranges with canary + auto-rollback; human gates retained for everything else | Zero unapproved changes; rollback exercises pass; audit completeness |
| Phase 4 — Research integration | JEPA/world-model and representation experiments feed candidate features/detectors through the same promotion pipeline | Measured improvement over baselines on held-out periods |

---

## 13. Open decisions

1. Exact initial regime dimensions and thresholds (and whether volatility is two dimensions: IV state and realized state).
2. Classifier approach for Phase 1: rule-based only, or rules plus a statistical/HMM baseline.
3. Event-calendar data source and licensing (official feeds vs vendor).
4. Default hysteresis, dwell time and confidence thresholds.
5. Which proposal classes become auto-promotable in Phase 3, if any, and under which evidence windows.
6. Retention periods for regime snapshots, feature history and evaluation artifacts.
7. What regime context is shown to pilot users and in which wording (analytics vs research framing).

---

## Final principle

**The fast loop adapts by choosing; the slow loop evolves by proving. Nothing changes live behaviour without evaluation, versioning and a gate — and every decision can be replayed from its evidence.**
