# Macro–Micro Adaptive Intelligence Engine — MarketPulse AI

> **Design date:** 27 December 2026  
> **Purpose:** Extend the Evidence Loop with continuously updated Indian macroeconomic, sector, company and market-sentiment intelligence, personalised to each user.  
> **Operating principle:** Continuously update evidence and state estimates; promote model changes only after validation, approval and monitoring. Do not allow uncontrolled live self-modification.

## 1. Product objective

MarketPulse should continuously monitor changes in the Indian and global economic environment, connect those changes to sectors, companies and market behaviour, and explain what may matter to each user's chosen watchlists, strategies and time horizon.

The engine has four jobs:
1. **Observe:** ingest official macro releases, company disclosures, licensed market data and permitted news/public information.
2. **Interpret:** estimate economic/market regimes, sector transmission channels, company-level exposure and sentiment.
3. **Personalise:** prioritise relevant information based on a user's explicitly selected instruments, sectors, horizon, experience and saved research.
4. **Learn safely:** compare prior hypotheses with later outcomes, evaluate model quality and promote only validated model versions.

It is a decision-support and research system. It must not become an unregistered personalised investment-advice service through chatbot wording or alert design.

## 2. Intelligence hierarchy

### Layer A — Global macro
- US Federal Reserve policy, US Treasury yields and dollar index.
- Global inflation, growth and central-bank policy.
- Crude oil, LNG, gold, key industrial commodities and freight.
- Geopolitical events, sanctions, trade restrictions and supply-chain disruptions.
- Global equity risk appetite and volatility.

### Layer B — India macro and policy
- RBI repo policy, MPC statements/minutes, liquidity and banking system conditions.
- CPI, WPI/PPI where applicable, GDP/GVA, IIP and labour indicators.
- INR exchange rates, foreign-exchange reserves and balance of payments.
- Government borrowing, fiscal deficit, Budget, capex and policy announcements.
- Bank credit, deposits, bond yields, money-market rates and liquidity.
- GST collections, e-way bills, vehicle registrations, power demand and other high-frequency indicators where the source and licence permit use.
- FPI/FII and DII flows, mutual-fund flows and exchange positioning data, with clear methodology.

### Layer C — Sector / industry microeconomics
- Demand indicators, capacity utilisation, order books and inventory.
- Input costs, commodity sensitivity, pricing power and margins.
- Import/export exposure, currency sensitivity and policy/tariff exposure.
- Sector credit growth, capex, regulation and competitive intensity.
- Sector earnings revisions and relative strength.
- Build sector transmission maps: macro variable → economic channel → sector → listed-company exposure → observable financial/market evidence.

### Layer D — Company microeconomics
- Results, audited annual reports, investor presentations and earnings-call transcripts where legally obtained.
- Revenue, volume, price/mix, margins, cash conversion, working capital and capex.
- Debt, interest coverage, refinancing, dilution and promoter/shareholding disclosures.
- Order wins/cancellations, management guidance, corporate actions and material announcements.
- Company-specific exposure to rates, FX, commodities, regulation, demand and supply chains.
- Compare actual results against prior guidance and consensus only when properly licensed.

### Layer E — Market microstructure and positioning
- Price/volume, breadth, relative strength and volatility.
- Index/sector contribution, advance-decline and concentration.
- Futures basis, options OI, IV, skew, Greeks, expiry and liquidity where licensed.
- FPI/DII activity and positioning, distinguishing published data from estimates.
- Gap risk, event calendars, market holidays and contract changes.

## 3. Data sources and governance

Prioritise primary official sources, then licensed vendors. Every observation must carry a source, timestamp, reference period, publication time, retrieval time, unit, frequency, revision status and licence/entitlement metadata.

### Primary India sources
- RBI Database on Indian Economy (DBIE), Monthly Bulletin, Weekly Statistical Supplement, MPC statements/minutes and official releases.
- MoSPI: GDP/GVA, CPI, IIP, PLFS and advance release calendar.
- Ministry of Finance: Union Budget, fiscal statements, borrowing calendar and official releases.
- NSE/BSE: corporate announcements, results, exchange statistics and market data subject to licence.
- SEBI: regulations, circulars, investor advisories and market studies.
- Ministry/sector regulators: relevant official sector data, including power, petroleum, roads, telecom, steel and other industry sources.
- PIB: government announcements, with original ministry document cross-checks.
- DGCI&S / trade data and other official export/import sources where accessible and permitted.

### Global sources
- Federal Reserve, US Treasury, BLS, BEA, EIA and CFTC where relevant.
- IMF, World Bank, OECD and BIS.
- OPEC and other official commodity data sources.
- Licensed news providers for timely event coverage; do not scrape or redistribute copyrighted content without rights.

### Source hierarchy
1. Official original release / exchange filing / regulator document.
2. Licensed data vendor with documented methodology and SLA.
3. Reputable newswire for timely event discovery, followed by primary-source confirmation.
4. Other public commentary only as low-confidence opinion/sentiment—not verified fact.

### Data quality rules
- Store both observation/reference period and publication timestamp.
- Preserve original values and revised values; never silently overwrite macroeconomic history.
- Detect revised GDP/CPI series, base-year changes, seasonal adjustment changes and methodology breaks.
- Align trading-session timezone and release timestamps; prevent look-ahead bias.
- Distinguish actual, provisional, revised, forecast and consensus values.
- Never use a future-published value in a historical backtest.
- Track stale feeds, missing observations, duplicate releases and conflicting sources.
- Respect vendor licences for display, derived analytics, AI ingestion, storage, exports and per-user distribution.

## 4. Sentiment engine: multiple independent signals

Do not reduce sentiment to a single opaque bullish/bearish score. Maintain separate, explainable components:

1. **Macro surprise:** actual versus consensus/previous value, direction, magnitude and historical context.
2. **Policy tone:** hawkish/dovish or tightening/easing language from official statements, with cited passages and human-validated taxonomy.
3. **News/event sentiment:** entity-linked event classification, source credibility, novelty, direction, severity and uncertainty.
4. **Company fundamentals:** results/guidance changes, earnings quality, leverage, cash conversion and revision direction.
5. **Market sentiment:** breadth, volatility, momentum, participation, flows and price response.
6. **Derivatives positioning:** OI changes, IV/skew, put/call metrics and positioning, explicitly marked as ambiguous and not direct proof of direction.
7. **User-specific relevance:** relevance to the user's watchlist/sector/strategy—not an estimate of what they should buy.

Each component should expose score and scale definition, evidence and source links, timestamp and freshness, confidence and sample size, directional ambiguity/counter-evidence, model version and calculation methodology.

A sentiment score is a summary of evidence, not a probability of profit or a standalone trade signal.

## 5. Regime detection and macro-to-micro transmission

Build a state-estimation layer, not a simplistic rules-only macro dashboard.

### Candidate regime dimensions
- Growth: accelerating / decelerating / contractionary / uncertain.
- Inflation: rising / easing / sticky / mixed.
- Monetary/liquidity: tightening / neutral / easing.
- Currency/external: INR pressure / stability / support.
- Risk appetite: risk-on / risk-off / mixed.
- Volatility: low / normal / elevated / stress.
- Market structure: trending / range-bound / event-driven / illiquid.

Use multiple observable indicators, robust normalisation and confidence ranges. Regime classification must allow mixed and unknown; it must not force a confident label.

### Transmission graph
Represent relationships as a versioned knowledge graph or typed mapping:

Macro event/variable → transmission channel → sector exposure → company exposure → market observation → user relevance.

Example:
- Higher crude prices may affect input costs, inflation and currency pressure.
- Impact differs between upstream producers, oil marketing companies, airlines, paints, chemicals and other energy-intensive sectors.
- Company hedging, inventory, pricing power, contracts and balance-sheet position can change the effect.
- Market price reaction may already reflect expectations.

The system should show the chain and supporting evidence rather than jump from crude up to a stock recommendation.

## 6. Personalised user intelligence

Each user gets a private context layer. Personalisation is based on declared preferences and explicit user actions—not inferred sensitive traits.

### User context
- Chosen instruments, sectors and indices.
- Chosen horizon: intraday, swing, positional or long-term research.
- Preferred language and explanation depth.
- Saved hypotheses, backtests and journal entries.
- User-selected risk constraints for simulation only.
- Notification frequency and quiet hours.
- Optional, consented read-only broker imports.

### User-facing outputs
- What changed since my last review brief.
- Macro/sector events affecting saved watchlists, with evidence.
- Company result and guidance change summaries.
- Market regime change alerts.
- Scenario explanations for the user's saved strategies.
- Post-trade attribution: which market conditions co-occurred with past outcomes.
- Questions to investigate—not unsolicited buy/sell calls.

### Personalisation boundaries
- The same public fact can be relevant to different users for different reasons, but private user data must never leak across accounts.
- Explain why an item is relevant (watchlist match, sector exposure, saved hypothesis).
- Let users edit preferences, pause alerts, clear history and disable memory.
- Do not infer financial capacity, vulnerability or risk tolerance from chat behaviour.
- Never tell the user a strategy is suitable based solely on behavioural patterns.

## 7. Self-learning architecture — controlled, not uncontrolled

### Learning loops
1. **Data feedback:** corrections, revisions, missing data and source-quality changes update data-quality metrics.
2. **Sentiment feedback:** compare sentiment classifications with later verified event labels and observed market response, without assuming price response proves event truth.
3. **Regime feedback:** evaluate whether regime classifications were stable and useful across different periods.
4. **Research feedback:** compare prior hypotheses with subsequent company/sector data and outcomes.
5. **User feedback:** explicit helpful/not-helpful ratings and corrected preferences improve relevance ranking; never let a single user's private feedback alter shared market facts.
6. **Trade outcome feedback:** user-authorised journal outcomes can personalise that user's explanations and retrospective analytics, not silently train a universal recommendation model.

### Model lifecycle
- Ingest → validate → feature build → train offline → time-based validation → stress test → champion/challenger comparison → human approval → versioned deployment → monitor → rollback if drift/failure.
- Use point-in-time datasets and purged/embargoed time-series validation where appropriate.
- Maintain out-of-sample and walk-forward evaluations.
- Avoid leakage from future revisions, future news, revised macro values or survivorship-biased constituents.
- Evaluate across multiple market regimes, not just one bull/bear period.
- Record model/data/code version for every user-visible insight.
- Keep a stable baseline and automatic rollback.
- Do not let an online model modify production weights directly from user clicks or one day's price movement.

### Learning metrics
- Macro release extraction accuracy.
- Entity linking precision/recall.
- Sentiment classification calibration and error by event class.
- Regime stability and transition detection delay.
- Alert precision, recall and user dismissal rate.
- Explanation factuality and citation coverage.
- Forecast calibration only if forecasting is separately approved and clearly labelled.
- Drift, stale-data rate and correction latency.
- Cross-user privacy leakage tests.

## 8. AI assistant response contract

For any market insight, the assistant should structure its answer as:

1. **What changed?** A factual observation with date/time and source.
2. **Why might it matter?** Explain the macro → sector → company/market transmission path.
3. **What is the evidence?** Show indicators, actual/previous/consensus where available and conflicting evidence.
4. **What is uncertain?** Explain data freshness, revisions, alternative explanations and missing data.
5. **Why is this relevant to this user?** Identify the user's chosen watchlist/sector/saved hypothesis.
6. **What can the user investigate next?** Offer neutral research actions, scenario analysis or backtesting—not an unregistered instruction to trade.

Every answer must distinguish fact vs interpretation vs scenario vs opinion; observed data vs model inference; public market context vs private user context; historical result vs hypothetical scenario vs forecast; educational information vs regulated investment advice.

## 9. Regulatory and ethical boundaries

This engine creates additional regulatory exposure because user-specific market analysis can become personalised investment advice depending on its content and delivery.

- Obtain Indian securities counsel's written classification of alerts, scores, watchlist insights, strategy analysis and chat responses.
- Do not provide personalised security-specific buy/sell/hold/target/stop/position-sizing instructions unless the appropriate IA/RA framework and registration/controls permit it.
- A disclaimer does not cure regulated conduct.
- If the business operates as a regulated RA/IA, comply with applicable AI-use disclosures and remain responsible for AI output, client data security, confidentiality and integrity.
- Keep research publication human-reviewed with version history and approval.
- Show conflicts, assumptions, limitations and sources.
- Avoid manipulative urgency, fear, guaranteed returns or encouragement of excessive trading.
- Provide user controls for personalisation, memory, notifications and data deletion.
- Keep audit logs of data access, model versions, user-visible insights and approval actions.

## 10. Reference architecture

### Services
- **Source Registry:** sources, licence terms, allowed use, SLA and reliability.
- **Economic Data Ingestion:** scheduled pulls and event-driven release ingestion.
- **Market Data Ingestion:** licensed prices, derivatives and corporate actions.
- **Document Intelligence:** parse official releases, filings and transcripts; preserve original document and cited spans.
- **Entity Resolution:** map company, sector, commodity, macro indicator and instrument identifiers.
- **Feature Store:** point-in-time macro, micro, sentiment and market features.
- **Regime Engine:** growth/inflation/liquidity/risk/volatility states.
- **Transmission Graph:** macro-to-sector-to-company relationships and evidence.
- **Sentiment Engine:** separate scores for event, fundamental, market and derivatives signals.
- **Personalisation Service:** per-user relevance ranking and preferences.
- **Evidence Loop:** link insight/hypothesis to backtest, execution and review.
- **Copilot Orchestrator:** approved tools, retrieval, policy checks and structured responses.
- **Governance Console:** model registry, approval, monitoring, audit and rollback.

### Initial implementation stack — aligned with the Go/Rust technical blueprint
- Go services for APIs, orchestration, ingestion workers, entitlements and scheduled workflows.
- Rust services/crates for numerical feature pipelines, quant analytics and performance-sensitive compute.
- A TypeScript single-page web application; React + Vite is the current candidate. Next.js is not selected.
- PostgreSQL for entities, user context, provenance, experiments and audit.
- Object storage for source documents and immutable raw snapshots, subject to rights.
- TimescaleDB or partitioned PostgreSQL for time series only if workload justifies it.
- Redis for cache/short-lived coordination only where useful.
- pgvector for document/user-memory retrieval with strict user and tenant access controls.
- A graph database only if relationship queries justify it; begin with relational edge tables.
- Model registry and experiment tracking with versioned artefacts.
- JEPA remains an R&D workstream; test Rust-native training/inference feasibility before production adoption.
- Modular monolith first; separate ingestion/compute jobs only where scaling or isolation requires it.
- See [the end-to-end technical blueprint](TECHNICAL_BLUEPRINT.md) for service boundaries, schemas, APIs, security, CI/CD and delivery gates.

## 11. Phased delivery

### Phase 0 — Data and legal feasibility
- Define source register and licence matrix.
- Confirm RBI/MoSPI/official source access and terms.
- Confirm market-data and news licences.
- Obtain counsel review of personalised insights and chatbot behaviour.
- Define point-in-time data model and time-series test fixtures.

### Phase 1 — Macro dashboard and evidence
- India macro calendar and release tracker.
- CPI, GDP, IIP, rates, liquidity, INR, crude and yields where available.
- Actual vs previous vs consensus where available.
- Source, publication time, reference period, revisions and methodology changes.
- Basic macro-to-sector map with human-reviewed relationships.

### Phase 2 — Sector/company intelligence
- Company filings and results ingestion.
- Entity mapping and financial metric extraction.
- Sector sensitivity maps and event summaries.
- Evidence-linked sentiment classification with confidence and counter-evidence.

### Phase 3 — Regime and user relevance
- Regime-state engine with mixed/unknown states.
- Watchlist relevance and saved-hypothesis context.
- Personalised briefs and opt-in alerts.
- Evaluate precision, usefulness and notification fatigue.

### Phase 4 — Controlled learning and copilot
- Offline model training/evaluation.
- Champion/challenger model deployment and rollback.
- Private per-user assistant over approved data/tools.
- Evidence Loop integration and retrospective analysis.
- Human review and regulatory approval before regulated research/advice features.

## 12. MVP recommendation

Do not attempt all global macro, all sectors and every listed company at once.

First release:
- India macro calendar and 8–12 key macro variables.
- Nifty/Bank Nifty plus 3–5 selected sectors.
- A limited company watchlist.
- Source-linked event summaries.
- Simple transparent regime states.
- User-specific relevance ranking based on explicit watchlists.
- Evidence Loop linkage to saved strategies.
- AI explanation only after source-grounded retrieval and permission checks.

Expand based on usage and data economics.

## 13. Official reference sources

- RBI Database on Indian Economy: https://data.rbi.org.in/
- RBI Monthly Bulletin and current statistics guide: https://rbi.org.in/Scripts/PublicationsView.aspx?id=24094
- RBI Weekly Statistical Supplement guide: https://rbi.org.in/scripts/PublicationsView.aspx?Id=24095
- RBI monetary policy and official communications: https://rbi.org.in/commonman/English/scripts/commpol.aspx
- MoSPI data and release calendar: https://mospi.gov.in/faq
- MoSPI 2026–27 advance release calendar: https://www.mospi.gov.in/uploads/documents/releaseCalender/1770293210621-ADVANCE%20RELEASE%20CALENDAR%202026-27%20FINAL%2005.02.2026.pdf
- SEBI Research Analyst Master Circular, February 2026: https://www.sebi.gov.in/legal/master-circulars/feb-2026/master-circular-for-research-analysts_99571.html
- SEBI Investment Adviser Master Circular, February 2026: https://www.sebi.gov.in/legal/master-circulars/feb-2026/master-circular-for-investment-advisers_99569.html
- NSE data sharing policy: https://www.nseindia.in/static/market-data/nse-data-policy

## Final design principle

MarketPulse should not claim to predict every market move. It should continuously update its understanding of the economy and markets, show the evidence and uncertainty, explain how developments may transmit to sectors and companies, and help each user investigate the implications for their own saved research.

The moat is a trustworthy, point-in-time evidence system plus controlled learning and private personalisation—not a black-box sentiment score or autonomous AI trader.
