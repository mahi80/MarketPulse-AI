# MarketPulse AI — Updated Execution Plan

> **Plan date:** 27 December 2026  
> **Planning horizon:** 90-day validation and MVP preparation, followed by a gated pilot.  
> **Market:** India — NSE cash equities and Nifty/Bank Nifty derivatives.  
> **Decision principle:** Validate customer pain, data rights and regulatory boundaries before committing the ₹5–10 lakh budget.

## 1. Strategic decision after competitor research

Do not build a broad clone of Screener, Trendlyne, Sensibull, TradingView or NSE Market Lens.

The competitive review changes the product thesis in four ways:

1. **Basic discovery is commoditising.** NSE Market Lens already offers natural-language stock screening and editable filters. Generic AI-to-screener is not a differentiator.
2. **Options features are mature and often bundled/free.** Sensibull offers extensive free functionality and is free for Zerodha users. A standalone option chain or payoff calculator is not enough to win.
3. **Research and backtesting are available at low/no entry cost.** Research & Invest markets broad free access to screeners, F&O dashboards, backtests and alerts. MarketPulse must demonstrate better workflow quality, data transparency or specialist depth—not merely feature count.
4. **AI research brings explicit responsibility.** SEBI's February 2026 RA Master Circular states that an RA/research entity using AI for client services remains responsible for data security, confidentiality, integrity and legal compliance, and must disclose the extent of AI use to clients.

**Updated positioning:** MarketPulse is a risk-first Indian market research workbench connecting market context, realistic strategy validation, trade journaling and a private data-grounded copilot. Its defensible assets should be calculation quality, historical-data integrity, workflow continuity and user trust.

## 2. Initial target customer and job-to-be-done

### Primary pilot persona
A serious self-directed Indian market participant who:
- follows Nifty/Bank Nifty and a focused equity watchlist;
- currently combines two or more tools, spreadsheets or broker screens;
- wants to understand market context and evaluate a hypothesis before acting;
- values downside/risk analysis and post-trade learning;
- is willing to pay for a repeatable workflow, not a stream of tips.

### Secondary discovery persona
Independent analysts, quant learners and small research teams who need reproducible backtests, sourced datasets and a research workspace.

### Do not target first
- Beginners seeking guaranteed profits or daily calls.
- High-frequency/tick-data institutions.
- Users primarily seeking automated order execution.
- Broad mutual-fund/wealth-advisory users.

## 3. Product scope: what to build and what not to build

### Build the narrow workflow

**Market context → hypothesis → scenario/payoff → historical validation → paper-trade/journal → review.**

| Capability | MVP decision | Differentiation requirement |
|---|---|---|
| Market overview | Build focused version | Breadth, sector leadership, volatility and event context with as-of timestamps |
| Watchlists | Build | Link instruments to saved hypotheses, alerts and journal entries |
| Basic stock screener | Defer / minimal | Do not duplicate NSE Market Lens; focus on reusable screens linked to research |
| Charting | Integrate or keep basic | Do not compete with TradingView's chart engine |
| Options chain | Build only if licensed | Clear source/time, contract metadata and data-quality checks |
| Greeks / IV / OI | Build focused analytics | Historical change/context and scenario interpretation, not another raw dashboard |
| Strategy payoff | Build | Scenario stress, breakeven, max loss and assumption transparency |
| Backtesting | Core differentiator | Indian costs, contract history, realistic fills, out-of-sample and reproducibility |
| Paper trading | Build after backtest validation | Persist assumptions and compare planned vs realised outcome |
| Trade journal | Core retention feature | Thesis, risk, execution, outcome and behavioural/process review |
| Personal AI copilot | P1 after tools are reliable | User-private, source-grounded, permission-aware and memory-controlled |
| Broker integration | Read-only later | User consent, provider terms, strict isolation; no order execution in MVP |
| Paid research/advice | Excluded initially | Requires separate legal classification and appropriate registrations/controls |

## 4. 90-day execution plan

### Stage 0 — Decision gates (Days 1–10)

**Deliverables**
- Interview script and competitor walkthrough checklist.
- 30–40 active trader interview targets and 10–15 analyst/quant interview targets.
- Product journey prototype (low-fidelity is sufficient).
- Data-vendor request-for-quotation pack.
- Written regulatory scope questions for securities counsel.
- Brand/company name availability checks.

**Exit criteria**
- At least 15 customer interviews completed before feature lock.
- Top three recurring unmet workflows documented with evidence.
- At least two written data quotations or a documented route to obtain them.
- Counsel has reviewed the proposed feature list and example marketing/chat interactions.

**Spend gate:** No large data commitment, full-time hiring or production infrastructure.

### Stage 1 — Data and quant proof (Days 11–30)

**Deliverables**
- Canonical instrument master and exchange/session calendar.
- Data adapter interface with source, licence, timestamp and entitlement metadata.
- EOD/delayed dataset for prototype use under confirmed permitted terms.
- Indicator calculations with deterministic golden tests.
- Strategy payoff engine and explicit assumptions.
- Backtest specification covering fees, taxes, slippage, liquidity, lot-size/contract changes, expiry handling and corporate actions as applicable.

**Exit criteria**
- Same input dataset and configuration produce reproducible outputs.
- Missing/stale/corrected data is detected and surfaced.
- No unlicensed live-feed redistribution.
- One end-to-end example can be independently checked against source data.

### Stage 2 — Thin usable MVP (Days 31–60)

**Deliverables**
- Login, user profile and watchlists.
- Market context page with a small, defensible metric set.
- One instrument detail page.
- Options analytics only for the selected licensed coverage.
- Strategy payoff and scenario stress.
- Basic backtest run, saved configuration and downloadable result.
- Trade journal with thesis, planned risk and review fields.
- Audit events, monitoring, backups and basic support workflow.

**Exit criteria**
- 10–15 design partners complete the core workflow without founder intervention.
- Calculation correctness passes agreed golden tests.
- User can trace displayed metrics to source and as-of time.
- Data costs and per-user entitlements are measurable.

### Stage 3 — Controlled pilot and willingness-to-pay (Days 61–90)

**Deliverables**
- Pilot onboarding for 25–50 users.
- Product analytics: activation, repeat usage, saved strategies, completed backtests and journal reviews.
- Weekly feedback and bug triage.
- Paid-plan price tests only for features whose data rights and legal status are cleared.
- AI copilot prototype only over deterministic approved tools; do not allow it to generate unsupported trading recommendations.

**Exit criteria**
- At least 30% of activated pilot users return weekly (initial hypothesis, not an industry benchmark).
- At least 10 users demonstrate repeat use of the full research-to-review workflow.
- At least 5 users make a credible paid commitment or paid-pilot offer.
- No unresolved critical data-rights, privacy or calculation-correctness issue.

If these criteria are not met, narrow or change the workflow before expanding scope.

## 5. After the first 90 days

### Release 1 — Reliable analytics SaaS
- Production-grade market context and instrument pages.
- Licensed options analytics for a limited instrument set.
- Reproducible strategy lab and journal.
- Subscription/entitlement controls.
- Support, monitoring, backup restoration and security review.

### Release 2 — Personal AI copilot
- Private per-user assistant.
- Tools restricted to approved calculations and licensed data.
- Source/time citations in answers.
- User-controlled memory and deletion.
- English first; Hindi support after quality evaluation.
- Evaluation for stale data, hallucinations, prompt injection, privacy isolation and unsafe financial claims.
- Explicit AI-use disclosures where the RA framework applies to research services.

### Release 3 — Research operations
- Research drafting, review, approval and publication history.
- Disclosures, conflicts and records.
- Qualified personnel and registration/compliance readiness.
- No paid regulated research until counsel confirms required approvals and controls are operational.

### Later, only if justified
- Read-only broker connections.
- Additional equities/derivatives/commodities coverage.
- B2B research workspace and APIs.
- Execution/algo marketplace only after a separate regulatory, broker and operational programme.

## 6. Data and compliance workstreams are launch blockers

### Data procurement
Obtain written answers for:
- Real-time, delayed, EOD and historical data products.
- NSE/BSE segments and instrument coverage.
- Expired options contracts and contract-master history.
- Commercial web/mobile display and number of end users.
- Storage, caching, derived analytics and AI/LLM ingestion.
- CSV/PDF export, API output and downstream redistribution.
- Per-user fees, minimum commitments, taxes and support/SLA.
- Data correction, uptime, latency and audit obligations.

Compare direct exchange products with at least two authorised vendors. Broker APIs may support user-authorised account features, but must not be treated as a general market-data redistribution licence.

### Regulatory scoping
Ask Indian securities counsel to review:
- Every paid and free feature.
- Screener outputs, scores, alerts and strategy examples.
- Chatbot prompts/responses and user-specific context.
- Marketing, testimonials and performance displays.
- Research reports, analyst involvement and compensation.
- Broker connectivity and any future order routing.
- AI-use disclosures, client data security and research records.

Do not assume “analytics only” or “not investment advice” labels settle classification.

## 7. Revised budget control

Keep ₹8 lakh as a ceiling for discovery and a lean prototype, not as a commitment to build every feature or secure every regulatory permission.

| Workstream | Initial control |
|---|---:|
| Customer discovery, prototype and product design | ₹40,000 |
| Data proof / permitted prototype datasets and vendor evaluation | ₹75,000 |
| Legal and regulatory scoping | ₹1,00,000 |
| Quant/data engineering prototype | ₹1,75,000 |
| Thin MVP engineering and cloud | ₹2,00,000 |
| Security, testing and pilot operations | ₹60,000 |
| Contingency / uncommitted reserve | ₹1,50,000 |
| **Total ceiling** | **₹8,00,000** |

These are internal planning caps, not vendor quotes. Release funds in stages. If commercial data licensing or registration costs exceed the provision, pause and re-scope; do not use unlicensed data or skip compliance to stay within budget.

## 8. Pricing experiments — not a price list

Do not finalise public pricing yet. Test three hypotheses after interviews:
- Entry: ₹0–₹299/month for limited EOD/delayed analytics, subject to licence.
- Pro: ₹499–₹999/month for saved workflows, analytics and journal.
- Quant: ₹1,499–₹2,999/month for advanced backtesting and scenario analysis, subject to data economics.

Compare price sensitivity against users' current combined spend on broker tools, charting, options analytics and research platforms. Do not assume users will pay just because a feature exists elsewhere.

## 9. Weekly founder scorecard

Track:
- Interviews completed and repeated pain points.
- Data-vendor responses and rights unresolved.
- Legal questions resolved / outstanding.
- Data quality and calculation-test pass rate.
- Activated users and weekly returning users.
- Completed hypothesis-to-review workflows.
- Saved strategies and journal reviews per active user.
- Paid commitments and conversion.
- Data + cloud cost per active user.
- Critical defects, stale-data incidents and privacy/security findings.

## 10. Immediate next actions

1. Freeze the MVP feature list around market context, licensed options analytics, realistic backtesting and journal.
2. Prepare a 1-page data-vendor RFQ and send to NSE/BSE and two authorised vendors.
3. Conduct the first 15 customer interviews before writing broad product code.
4. Commission a written legal review of the proposed product journeys and AI assistant.
5. Build the data model, test fixtures and backtest specification while procurement/legal work proceeds.
6. Run a prototype pilot; release the next budget tranche only if users repeatedly complete the workflow and data economics are viable.

## 11. Go / no-go decision

**Go** if users repeatedly use the workflow, data rights are commercially viable, calculations are trusted, and counsel confirms a permissible launch path.

**Narrow / pivot** if users value only one module or data economics make real-time derivatives expensive. Consider EOD research, delayed data, or a B2B analytics workflow instead.

**No-go / pause** if the product depends on unlicensed redistribution, misleading performance claims, unregistered personalised advice, or backtests that cannot be independently reproduced.

---

*This is an execution plan, not legal or investment advice. Regulatory requirements and vendor terms must be reconfirmed against current primary documents before launch.*


## 12. Strategic update after deep gap analysis — 27 December 2026

The competitor review shows that AI screening, options analytics, sophisticated options backtesting, broker-imported journals and AI trade coaching already exist. The earlier broad “integrated analytics workbench” is not sufficiently differentiated by itself.

**Updated product hypothesis: Evidence Loop.** Connect a user's hypothesis, exact market-data snapshot, strategy definition, reproducible backtest, paper/actual fills and post-trade review. The differentiator to validate is provenance, reproducibility and continuity—not another dashboard or chatbot.

### Revised MVP order
1. Customer discovery and hands-on competitor task tests.
2. Evidence Loop data model: immutable run ID, strategy/version/config, dataset provenance, contract metadata, cost/fill assumptions.
3. Narrow backtest slice using legally permitted data and golden tests.
4. CSV/contract-note import and reconciliation of actual fills.
5. Market-regime attribution and review, with sample sizes and uncertainty.
6. Private AI coach only after calculations and permissions are dependable.

### Explicitly defer
- General AI stock screener.
- Full TradingView-style charting.
- Generic options chain/payoff clone.
- Standalone journal product.
- Automated execution and unreviewed trading recommendations.

### Validation gate before expanding
At least 8 of 20 target traders should independently describe the same evidence/review workflow pain; at least 5 should agree to test a prototype using real historical examples; at least 3 should make a credible paid-pilot commitment. These are internal decision thresholds, not market benchmarks.

The detailed evidence, competitor coverage matrix, gap ranking, interview script and test checklist are in [research/INDIA_MARKET_GAP_ANALYSIS_2026-12-27.md](../research/INDIA_MARKET_GAP_ANALYSIS_2026-12-27.md). If the Evidence Loop hypothesis is not validated, narrow or pivot before releasing further budget.


## 13. Macro–Micro Adaptive Intelligence Engine

Add a strategic intelligence layer that monitors global and Indian macroeconomics, sector/company microeconomics, market structure and derivatives positioning. It should connect macro events to sector/company exposure, calculate separate evidence-based sentiment components, detect uncertain market regimes and rank developments by each user's explicit watchlists and saved hypotheses.

**Self-learning must be controlled:** update data-quality and relevance from feedback; train models offline; validate with point-in-time, walk-forward and out-of-sample tests; compare champion/challenger versions; require approval; version every output; monitor drift and roll back. Do not allow uncontrolled online model-weight changes from user clicks or daily market moves.

**Personalised output:** what changed, why it may matter, supporting sources/timestamps, counter-evidence, uncertainty and why it is relevant to the user's saved interests. Keep factual observation, model inference, scenario and advice distinct. Personalised security-specific recommendations remain gated by the applicable SEBI IA/RA framework and counsel approval.

The detailed architecture, official source register, data governance, sentiment dimensions, regime detection, transmission graph, learning lifecycle, assistant response contract and phased delivery are documented in [architecture/MACRO_MICRO_ADAPTIVE_INTELLIGENCE_ENGINE.md](../architecture/MACRO_MICRO_ADAPTIVE_INTELLIGENCE_ENGINE.md).
