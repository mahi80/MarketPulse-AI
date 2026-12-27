# India Market Gap Analysis — MarketPulse AI

> **Research date:** 27 December 2026  
> **Market:** Indian retail investing, cash equities, index/stock derivatives and trader productivity tools.  
> **Method:** Public product documentation and pricing/features, exchange/regulatory sources, SEBI Investor Survey 2025 and public vendor pages.  
> **Important limitation:** This is desk research, not a mystery-shopper test, customer interview study, vendor contract review or independent audit. A feature not found in public documentation is labelled “not verified”, not “does not exist”.

## 1. Executive conclusion

The original “one integrated platform” thesis is not enough. The competitive market has moved further than a basic feature scan suggests:

- NSE MarketLens offers natural-language screening over 2,000+ NSE-listed stocks, editable filter logic, saved screens and CSV export.
- Quantsapp now markets one-second historical options data, full option chains, Greeks, bid/ask, costs, slippage, robustness checks, margin estimates, plain-English strategy specification and multi-symbol backtesting.
- Opstra offers options backtesting, intraday simulation, volatility surface, OI dynamics, paper portfolios and strategy execution.
- TradeDiary, TradesViz, TradeLore, Jorli and Trade Trackr show that journals, broker imports, psychology tracking, AI review and trader analytics are already an active product category.
- SEBI's Investor Survey 2025 points to practical trust and service gaps, including technical platform issues and mis-selling/product-suitability concerns.

**Therefore, MarketPulse must not claim that Indian traders lack screeners, AI, options analytics, backtesting or journals. Those needs already have products.**

The plausible opportunity is narrower:

> **A broker-neutral, evidence-led personal trading research system that connects the user's hypothesis, the market regime at the time, the exact data and assumptions used, the test/replay, actual fills, and the post-trade review—then lets a private assistant explain the evidence.**

Even this is a hypothesis, not proven whitespace. It needs user interviews and a prototype test before investment.

## 2. Competitive reality: feature-by-feature coverage

Legend: **Strong** = explicitly marketed/documented; **Present** = feature exists but scope/quality may vary; **Not verified** = public sources reviewed did not establish depth; **Unknown** = requires hands-on testing.

| Capability | Existing coverage observed | MarketPulse implication |
|---|---|---|
| Natural-language stock screening | NSE MarketLens, Marketapp and other AI tools | Not a differentiator. |
| Fundamental stock screening | Screener, Tickertape, Trendlyne, NSE MarketLens, StockEdge | Avoid rebuilding a broad screener. |
| Charting and indicators | TradingView, broker terminals, Trendlyne, StockEdge | Integrate/complement; do not build a chart engine. |
| Options chain, OI, PCR, IV and Greeks | Sensibull, Opstra, Quantsapp, broker platforms | Table stakes for F&O audience. |
| Strategy builder and payoff | Sensibull, Opstra, Quantsapp and broker platforms | Need superior evidence/validation, not another payoff graph. |
| Historical options backtesting | Quantsapp and Opstra, among others | No longer an open gap by itself. |
| High-resolution historical options data | Quantsapp publicly claims one-second option-chain history since Sep 2021, including bid/ask, Greeks and costs | A difficult and expensive area to match. |
| Realistic costs and slippage | Quantsapp publicly describes brokerage/taxes and bid-ask slippage; Opstra offers backtesting/simulation | Need independent verification and transparent modelling. |
| Robustness analysis | Quantsapp publicly describes drawdown, worst-day, removal of best 10%, probabilistic/deflated Sharpe and market-condition splits | A major part of our intended differentiator is already appearing in products. |
| Strategy replay / paper trading | Opstra, TradeDiary and other products | Table stakes in trader productivity. |
| Broker-imported trade journal | TradeDiary, TradeLore, TradesViz, Jorli, Trade Trackr | Highly competitive category; do not launch a journal-only product. |
| Psychology / behavioural journaling | Jorli and TradeDiary publicly document mood/psychology and behavioural analysis | Not a unique feature. |
| AI analysis of actual trader behaviour | TradeDiary, Jorli, TradesViz and others | Generic AI coach is not unique. |
| Full hypothesis-to-outcome evidence chain | Not established consistently across public product descriptions | Potential differentiation; validate via product walkthroughs. |
| Data provenance and reproducibility of each backtest | Some competitors provide rich datasets and reports; uniform provenance/versioning not verified | Potential gap, but test competitors hands-on. |
| Cross-tool broker-neutral personal research memory | Journals import brokers; market tools retain screens/strategies; complete cross-workflow memory not verified | Potential gap, subject to privacy and API permissions. |
| Independent validation of backtest assumptions | Vendors describe controls; independent audits not established from public pages | Build transparent test reports; do not imply competitor calculations are wrong. |
| Human-reviewed, compliance-ready research workflow | Established research firms have workflows; SaaS depth varies | Possible B2B opportunity, but regulated and sales-intensive. |

## 3. What the market has already solved

### A. Equity discovery
NSE MarketLens user documentation describes real-time screening across 2,000+ NSE-listed stocks, financial ratios, custom equations, natural-language Ask AI, editable generated filters, saved screens and CSV export. This makes a natural-language screener a weak launch proposition.

**Decision:** Do not put a general-purpose equity screener in the first release. Offer saved watchlists and a small number of contextual screens only where they feed a broader research workflow.

### B. Options analytics and strategy testing
Quantsapp's public backtesting pages describe one-second options history, every strike/expiry, bid/ask, IV and Greeks, multiple datasets, brokerage and statutory charges, slippage, margin, market-regime analysis, robustness checks and strategy comparison. Opstra documents options backtesting, intraday simulation, expired-contract OI, volatility surface and paper portfolios.

**Decision:** A basic options workbench or a simple backtester cannot be our moat. Competing directly on data depth may require substantial licensing and engineering spend. First prove a narrower user problem and price the required data.

### C. Journals and AI coaches
TradeDiary describes broker integrations, trade analytics, chart replay, AI coaching, paper trading and backtesting. TradesViz advertises broad broker coverage, advanced analytics, AI checks, simulation and replay. TradeLore positions itself around imported trades, pre/post-market plans, notes and analytics. Jorli offers a free journal, broker sync, psychology tracking and AI review. Trade Trackr combines broker sync, FIFO/charges and market intelligence.

**Decision:** Do not build a standalone trading journal. Journaling should be the persistence layer of a research-to-review workflow, with a clear reason to return beyond P&L charts.

## 4. Candidate gaps ranked by attractiveness

Scoring: 1–5, where 5 is strongest. “Evidence” rates public evidence of a gap, not product attractiveness. “Build difficulty” 5 means difficult. “Commercial potential” is an initial hypothesis.

| Candidate gap | Evidence strength | User value hypothesis | Build difficulty | Commercial potential | Recommendation |
|---|---:|---:|---:|---:|---|
| End-to-end hypothesis → data snapshot → backtest/replay → actual fills → review | 3 | 5 | 4 | 4 | **Explore first** |
| Backtest provenance, reproducibility and assumption audit | 3 | 5 | 4 | 4 | **Core technical thesis** |
| Cross-broker, broker-neutral personal research workspace | 3 | 4 | 3 | 4 | **Explore second** |
| Market-regime context linked to a trader's own results | 3 | 4 | 4 | 4 | **Strong differentiator candidate** |
| AI coach that cites actual trades and exact calculations | 2 | 4 | 3 | 3 | **Build only after reliable data** |
| Bilingual, explainable financial education / interface | 2 | 3 | 2 | 3 | **Test with user segments** |
| Better investor support, issue explanation and grievance guidance | 4 | 4 | 2 | 2 | **Possible low-cost trust feature** |
| Broad AI stock screener | 1 | 2 | 2 | 2 | **Do not prioritise** |
| Another options chain/payoff calculator | 1 | 2 | 3 | 2 | **Do not prioritise** |
| Generic trading journal | 1 | 2 | 2 | 2 | **Do not prioritise** |
| Full TradingView-style charting terminal | 1 | 2 | 5 | 2 | **Do not build** |

## 5. The five gaps worth testing

### Gap 1 — Research provenance and reproducibility

**User problem hypothesis:** Traders see a backtest result but may not be able to reconstruct precisely which data snapshot, contract master, expiry calendar, charges, slippage assumptions, strategy code version and configuration produced it.

**Proposed MarketPulse feature:**
- Every experiment gets a unique immutable run ID.
- Store strategy definition, code/version hash, parameters and instrument universe.
- Store dataset source, licence/entitlement reference, time range, as-of timestamp and corrections/version.
- Record contract specifications, lot-size history, expiry calendar and transaction-cost schedule.
- Record fill assumptions and missing-data policy.
- Re-run the same experiment and compare output hashes/metrics.
- Produce a “backtest evidence card” showing assumptions, limitations and data coverage.

**Why it matters:** Trust is more valuable than a visually attractive equity curve. This is difficult to do well and creates a defensible engineering standard.

**Risk:** Competitors may already provide parts of this. Quantsapp publicly documents detailed datasets and robustness reporting; validate exact reproducibility/provenance through hands-on tests.

### Gap 2 — Market-regime attribution tied to the user's own trades

**User problem hypothesis:** A trader can see market indicators and can see their own P&L, but may struggle to connect outcomes to the market conditions that existed when each trade was made.

**Proposed feature:**
- Tag each trade/session with observable context: trend/range, realised volatility, India VIX band, gap, breadth, event day, expiry proximity and liquidity proxy.
- Analyse the user's historical outcomes by context.
- Show sample size and uncertainty; do not turn correlations into advice.
- Compare strategy performance across regimes and show when the sample is too small.
- Allow user-defined regimes and transparent thresholds.

**Why it matters:** Connects market analytics to personal learning rather than simply displaying more charts.

**Risk:** Data availability, survivorship and small samples. Avoid predictive claims and personalised recommendations unless appropriately authorised.

### Gap 3 — One evidence chain across broker fills and research experiments

**User problem hypothesis:** Users have broker tradebooks, separate strategy backtests, screenshots, notes and spreadsheets. They cannot easily compare planned versus actual execution and review.

**Proposed feature:**
- Import read-only tradebook/contract-note data with user consent.
- Reconcile fills, partial fills, charges, taxes and FIFO lots.
- Link an actual trade to a saved hypothesis, backtest version or paper-trade scenario.
- Compare expected versus actual entry/exit, slippage, costs and risk.
- Preserve a user-editable audit trail.

**Why it matters:** The workflow follows the user from idea to actual outcome.

**Risk:** Broker APIs, permissions, credentials and statement formats vary. Build CSV/contract-note import first; use read-only scopes and never request order permissions for a journal feature.

### Gap 4 — Market context that explains, not predicts

**User problem hypothesis:** Users receive large quantities of OI, IV, breadth, institutional flow and news metrics but struggle to understand what changed, what is stale and what cannot be inferred.

**Proposed feature:**
- A timestamped daily/intraday context snapshot.
- Explain metric movement in plain English with source and calculation.
- Distinguish observed facts from interpretation.
- Show conflicting signals and uncertainty.
- Link each context snapshot to later trade outcomes for learning.
- No “smart money says buy” or deterministic direction claims.

**Why it matters:** Trust, comprehension and decision preparation.

**Risk:** NSE and broker platforms are improving native discovery and AI. The differentiator must be user-specific context and post-session evaluation, not another market summary.

### Gap 5 — Trust, reliability and user support

**Evidence:** SEBI's Investor Survey 2025 reports technical issues with trading platforms/apps and mis-selling/product-suitability concerns among leading complaints in its relevant survey table.

**Proposed feature:**
- Data freshness and outage status.
- Clear explanation when a calculation is unavailable or data is stale.
- Visible fee/cost assumptions.
- Correction history for data/analytics.
- In-product issue reporting and ticket tracking.
- Plain-language explanation of broker contract notes and charges (informational only).
- Product suitability and risk disclosures; no manipulative urgency.

**Why it matters:** This is a practical pain point supported by survey evidence, and can differentiate service quality even if analytics parity is hard.

**Risk:** MarketPulse is not a broker; it cannot resolve exchange/broker disputes or imply authority to adjudicate them.

## 6. What is not a gap — stop spending on these claims

1. “India needs an AI stock screener.” NSE MarketLens already provides natural-language screening.
2. “No one has serious options backtesting.” Quantsapp and Opstra publicly document sophisticated backtesting and simulation.
3. “No one offers AI trading journals.” Several Indian and global products now do.
4. “No one integrates brokers.” Multiple journal products support broker imports or sync.
5. “A chatbot is our moat.” AI assistants are appearing in exchange, research, options and journal products.
6. “One dashboard for everything is automatically better.” A wide dashboard can be more confusing and expensive than a focused specialist tool.

## 7. Recommended first product: Evidence Loop

The proposed first product is no longer a general Market Context + Options dashboard. It is an **Evidence Loop** for one trader persona.

### Core user journey
1. User creates a hypothesis (manual or assisted).
2. System captures the market/data context and exact timestamp.
3. User defines entry, exit, sizing, stop/adjustment rules and assumptions.
4. Quant engine tests it on licensed historical data, with realistic charges and fills.
5. System reports return, drawdown, tail days, regime splits, sensitivity and sample size.
6. User paper-trades or records an actual trade.
7. Broker/CSV fills reconcile against planned assumptions.
8. User reviews what happened and records a lesson.
9. Private copilot answers questions using only the user's authorised records and verified calculations.

### MVP scope
- Hypothesis/strategy specification.
- Saved experiment configurations and immutable run IDs.
- Limited, licensed historical dataset.
- Backtest engine for a narrow instrument set.
- Cost and fill assumptions visible.
- Drawdown and regime attribution with sample counts.
- Paper-trade/journal record.
- CSV import for actual fills.
- Source/time provenance.
- AI coach deferred until all underlying calculations are trusted.

### Do not include in first MVP
- General stock screener.
- Full real-time option-chain terminal.
- Automated execution.
- Broker credential storage.
- General-purpose AI market prediction.
- Paid research calls or personalised securities recommendations.

## 8. Data strategy implications

The moat depends on data, but data is also the largest commercial and legal risk.

- NSE's Data Sharing & Usage Policy requires a relevant agreement describing intended use and manner of receipt, transmission, handling and dissemination. Redistribution is not permitted except as agreed in that agreement.
- Quantsapp's public product claims show that high-resolution options history, bid/ask, Greeks, order flow, costs and historical contract details are already commercially available in at least one competing product. This sets a high bar for a derivatives-data clone.
- Broker APIs should not be assumed to grant rights for multi-user redistribution or a commercial analytics feed.

**Recommended path:**
1. Start with permitted EOD/delayed datasets and CSV imports.
2. Ask two authorised vendors and the exchanges for written quotes for the exact narrow product.
3. Ask explicitly about expired options, per-user pricing, derived analytics, storage, AI processing, exports and multi-tenant display.
4. Build the domain model and data adapters independently of the vendor.
5. Only then decide whether real-time F&O analytics is economically viable.

## 9. Regulatory and AI implications

The February 2026 SEBI Master Circular for Research Analysts states that a research analyst/research entity using AI tools for client services remains responsible for client-data security, confidentiality and integrity, research services based on AI output and legal compliance. It also requires disclosure of the extent of AI use to clients at the relevant terms-and-conditions stage and additional disclosure when required.

Implications:
- The copilot must be treated as a governed product capability, not an informal add-on.
- Preserve the evidence behind research and AI-assisted output.
- Define what AI generated, what a human reviewed and who approved publication.
- Do not let AI generate or distribute security-specific recommendations outside the legally approved operating model.
- Have counsel review whether features, alerts, reports and personalisation trigger RA/IA requirements.

## 10. Competitor validation checklist

Before asserting any gap, run the same tasks in competitor products (subject to trial/access) and record screenshots, pricing, steps and limitations:

| Test | What to check |
|---|---|
| Create an options hypothesis | Can the product capture complete rules, adjustments and missing assumptions? |
| Reproduce a backtest | Can the same run be recreated with exact data/config/version? |
| Inspect data provenance | Does it show source, time, contract history, corrections and coverage? |
| Test realistic execution | Does it model bid/ask, partial fills, liquidity, costs and slippage? |
| Analyse regimes | Can it attribute outcomes to market context with sample sizes? |
| Import actual fills | Does it reconcile contract notes, charges, partial exits and FIFO? |
| Link plan to execution | Can an actual trade be compared with its original backtest/hypothesis? |
| Review AI answer | Does it cite exact records/calculations and abstain when data is missing? |
| Export and delete | Can users export their data and understand deletion/retention? |
| Test privacy boundaries | Can one user ever retrieve another user's records? |

## 11. Customer validation questions

Interview at least 20 active traders and 5 independent research/quant users. Ask for actual examples, not opinions about feature ideas.

1. Show me the last strategy you tested. Which tools and files did you use?
2. How did you know the historical data and contract specifications were correct?
3. What costs or slippage did your test include?
4. Show me how you reviewed the actual trade against your original plan.
5. Which information do you manually copy between broker, options analytics, charting and spreadsheets?
6. What do you pay for today, and what would you cancel if a new product worked?
7. What is the most recent analytics result you did not trust, and why?
8. Would you pay to preserve a reproducible evidence trail, or do you consider it a free feature?
9. What data would you be willing to connect or upload, and what privacy restrictions matter?
10. What must the product do in the first 10 minutes for you to use it every trading week?

**Validation threshold:** Do not build the whole platform unless at least 8 of 20 target traders independently describe the same workflow pain, at least 5 agree to test a prototype with real historical examples, and at least 3 make a credible paid-pilot commitment. These are internal decision thresholds, not market benchmarks.

## 12. Revised priority and investment decision

| Priority | Work item | Decision |
|---|---|---|
| P0 | Customer interviews and competitor task tests | Start immediately |
| P0 | Data-rights and historical-contract quote | Start immediately |
| P0 | Evidence Loop prototype and domain model | Build thin slice |
| P0 | Reproducible backtest spec and golden tests | Core engineering |
| P1 | CSV/contract-note fill import and reconciliation | After core model |
| P1 | Market-regime attribution | After data quality |
| P1 | Private AI coach with citations | After validated tools |
| P2 | Broad real-time options dashboard | Only if users/data economics justify |
| P2 | B2B research workspace | Separate discovery track |
| Deferred | AI stock screener, full charting, automated execution, tips | Do not build now |

## 13. Sources and references

### Official / regulatory
- SEBI Investor Survey 2025 (90,000+ households; investor motivations, barriers and complaints): https://www.sebi.gov.in/web/?file=https%3A%2F%2Fwww.sebi.gov.in%2Fsebi_data%2Fattachdocs%2Fjan-2026%2F1768910470286.pdf
- SEBI Investor Survey 2025, complaints section (PDF page 93): https://www.sebi.gov.in/sebi_data/commondocs/jan-2026/Investor%20Survey%202025%20Main%20Report.pdf#page=93
- SEBI Master Circular for Research Analysts, February 2026, section 1.7 on AI: https://www.sebi.gov.in/sebi_data/attachdocs/feb-2026/1770375507051.pdf
- SEBI study on individual equity derivatives traders (July 2025): https://www.sebi.gov.in/sebi_data/attachdocs/jul-2025/1751900802566.pdf
- NSE Data Sharing & Usage Policy: https://www.nseindia.in/static/market-data/nse-data-policy

### Market products
- NSE MarketLens user guide: https://marketlens.nseindia.in/screener-guidelines
- Quantsapp options backtesting: https://www.quantsapp.com/backtesting
- Quantsapp historical data coverage: https://www.quantsapp.com/backtesting/data
- Opstra options analytics: https://www.definedgesecurities.com/products/opstra/
- TradeDiary features: https://tradediary.in/features
- TradesViz India journal: https://www.tradesviz.com/in/trading-journal-india/
- TradeLore: https://www.tradelore.co.in/trading-journal-india
- Jorli: https://www.jorli.in/
- Trade Trackr: https://tradetrackr.in/

## 14. Final recommendation

Do not invest in a wide analytics suite yet. Run a 3–4 week discovery sprint around one proposed product: **Evidence Loop**.

The strongest potential differentiator is not “AI for Indian markets”; it is a trusted, reproducible record of what a trader believed, what data and assumptions were used, how the strategy behaved historically, what actually executed, and what the user learned.

This is a testable hypothesis. If users do not repeatedly need that chain—or will not pay for it—MarketPulse should pivot before spending the remaining budget.
