# MarketPulse AI — Business, Product & Engineering Blueprint

> **Status:** Concept / discovery stage  
> **Market:** India — NSE equities, Nifty, Bank Nifty and F&O  
> **Positioning:** Research-led market intelligence with an AI-powered analytics SaaS platform  
> **Initial capital planning assumption:** ₹5–10 lakh; working plan ₹8 lakh  
> **Founder role:** Founder & CTO; engage qualified market research and compliance professionals  
> **Repository policy:** This is the single source of truth for business strategy, product, technology, research operations and launch planning.

## 1. Vision and positioning

Build a trustworthy Indian market-research and trading-intelligence platform that helps retail investors and active traders understand market conditions, evaluate quantitative strategies and manage risk.

MarketPulse AI is not a tips channel. Its differentiation:
- Reliable, timestamped and properly licensed market data.
- Explainable technical, equity and derivatives analytics.
- Reproducible backtesting with realistic costs and slippage.
- AI explanations grounded in validated data.
- Research governance, transparent methodology and auditability.
- Clear risk communication; no guaranteed-return or daily-income promises.

The business has two complementary lines, built under one brand:

1. **Analytics SaaS:** A software platform for market dashboards, scanners, options analytics, strategy testing, journals and AI-assisted data exploration.
2. **Research services:** Equity, sector and derivatives research, offered only after the applicable SEBI registration, eligibility, supervision and compliance requirements are satisfied.

## 2. Original strategic thesis — how this becomes a business

The core idea is to build a business that earns from helping market participants make better-informed decisions, while building a reusable technology product rather than depending only on individual analyst calls.

### The strategic choice

Build **both a research business and an AI analytics platform**, but sequence them carefully:
- The software platform is the scalable product: recurring subscriptions, repeatable workflows and self-service analytics.
- The research capability is the credibility and domain-intelligence layer: methodology, market interpretation and human review.
- Research distribution must remain gated by the applicable SEBI registration and compliance requirements. Until then, focus public monetisation on features that have been reviewed as permissible analytics/education, not disguised recommendations.

### Start with a sharp market wedge

Do not launch as a platform for every trader and every instrument. Begin with Indian cash equities and index derivatives, with a particularly strong workflow for Nifty and Bank Nifty users:
1. Understand the market context and breadth.
2. Inspect price, volume, volatility and options positioning from licensed data.
3. Compare possible strategy payoffs and downside exposure.
4. Test a hypothesis against historical data with realistic costs.
5. Record the trade thesis and review outcomes.

This workflow gives users a reason to return even when they do not place a trade. It also differentiates the product from tip-selling channels.

### The compounding advantage

The intended moat is not an opaque AI model. It is the combination of:
- Clean, licensed, normalised and timestamped Indian market data.
- Reliable calculations and reproducible quant research.
- A growing library of tested strategies, scenarios and explainable research.
- User workflows such as watchlists, alerts, journals and saved analyses.
- Governance: source traceability, version history, review and risk disclosures.

The AI copilot sits on top of this foundation. It explains and helps navigate verified information; it must not fabricate facts or autonomously turn uncertainty into a trade instruction.

### Business model and sequencing

- **Phase 1:** Validate the problem with active traders; ship a useful analytics MVP; measure engagement and willingness to pay.
- **Phase 2:** Introduce paid software tiers only after data costs, user value and support economics are understood.
- **Phase 3:** Establish a compliant research operation with qualified professionals and required registrations before charging for regulated research or personalised advice.
- **Phase 4:** Expand instruments, data coverage and advanced quant workflows only when retention and unit economics justify the investment.

Avoid building the company around daily tips, guaranteed returns, high-pressure sales, unverified performance claims or expensive infrastructure before product-market evidence exists.

### Founder operating principle

Use the founder's technology capability to own the platform, data architecture, AI, security and delivery. Bring in qualified market-research, quant and compliance expertise for the specialist responsibilities. Keep the first team lean and spend the initial ₹5–10 lakh budget on validating the product, licensing data correctly and establishing compliance—not on a large engineering organisation.

## 3. Target customers

1. Equity investors who need screening and structured research.
2. Active cash-market traders who need technical and market-breadth analytics.
3. Nifty and Bank Nifty derivatives traders who need options and volatility analytics.
4. Advanced retail users who need backtesting, journaling and risk analysis.

Start with a narrow, useful product for Indian markets. Validate demand before expanding asset classes or attempting to build an institutional terminal.

## 4. Product pillars

### Market Overview
- Nifty, Bank Nifty and supported market indices.
- Market breadth, sector overview and volatility context.
- Watchlists and configurable alerts.
- Source and timestamp visibility.

### Equity Analytics
- Technical indicators and configurable scanners.
- Fundamental/sector research views where licensed data is available.
- Historical price and volume analysis.
- Research workspace and report publishing, subject to regulatory controls.

### Derivatives Intelligence
- Options-chain visualisation.
- Open interest and change in OI.
- Put-call ratio and implied-volatility views.
- Expiry and strike analysis.
- Strategy payoff and risk visualisation.

### Quant Strategy Lab
- Historical strategy simulation.
- Fees, taxes where applicable, slippage and realistic execution assumptions.
- Out-of-sample testing and walk-forward evaluation.
- Controls against look-ahead bias, survivorship bias and data leakage.
- Exportable experiment results and reproducible configurations.

### Personalised AI Market Copilot — one assistant per user

Every subscriber should have a private, personalised MarketPulse assistant. This is a core product capability, not a generic chatbot bolted onto the dashboard.

**What it should do**
- Answer natural-language questions about current and historical market data that the user is entitled to access.
- Explain indices, stocks, indicators, options chains, OI, IV, PCR, Greeks and strategy payoffs.
- Understand the user's selected markets, watchlists, preferred timeframes, experience level and explicitly saved preferences.
- Recall the user's own saved analyses, strategy experiments and prior conversations when the user has enabled memory.
- Generate a personalised market brief based on the user's watchlists and selected interests.
- Explain charts and dashboard metrics in plain language.
- Help users construct and test hypothetical strategies in the Quant Strategy Lab, including costs, slippage and downside scenarios.
- Link answers to the underlying data, source and timestamp; clearly state when data is stale, unavailable or outside the user's entitlement.

**Personalisation model**
- Maintain a user-controlled profile: preferred instruments, sectors, timeframes, language, experience level and notification preferences.
- Keep conversation history and saved memories scoped to the individual user.
- Separate durable preferences from temporary conversation context.
- Let users inspect, correct, disable and delete saved assistant memories.
- Do not infer sensitive attributes or silently create a risk profile. Collect only information needed for a clear product purpose and with appropriate consent.
- Do not use one user's private chats, portfolio information or saved context to answer another user's questions.

**Assistant boundaries**
- The copilot explains data and supports research; it must not invent market facts or imply certainty.
- Do not present personalised security-specific buy/sell recommendations, portfolio instructions or regulated advice unless the business has the appropriate registration and controls.
- No autonomous order execution in the MVP.
- Disclose uncertainty, assumptions and data freshness; provide risk context rather than profit promises.
- Use human-reviewed, approved research as a distinct source from model-generated explanation.

**AI system design**
- Authenticated chat API resolves the user's identity and entitlements before retrieval or tool execution.
- A policy/orchestration layer selects approved tools: market-data lookup, indicator calculation, options analytics, strategy payoff, backtest retrieval and approved research search.
- Retrieve public/licensed market data separately from private user context; combine only after tenant and entitlement checks.
- Use a per-user memory store and conversation store with strict user/tenant isolation. Apply database row-level security and scoped vector-search filters; never rely on prompt instructions alone for access control.
- Ground answers in tool outputs and retrieved sources. Return citations/provenance and timestamps in the chat response.
- Add prompt-injection defences, tool allowlists, input/output validation, rate limits, audit events and evaluation tests.
- Keep model providers and data processors behind a controlled service boundary; define retention, deletion, encryption and vendor data-use terms before launch.

**Suggested implementation**
- Chat UI: streaming conversation panel embedded in the MarketPulse dashboard.
- Backend: Go chat/API and orchestration services with typed tool contracts; Rust services for latency-sensitive analytics and compute-heavy workloads.
- Context: PostgreSQL tables for user preferences, conversations and saved memories; pgvector only where semantic retrieval is useful.
- Security: tenant_id/user_id scoping, row-level security, least privilege, encryption, explicit consent and auditable memory operations.
- Evaluation: golden question sets for market facts, tool correctness, stale-data handling, privacy isolation, hallucination resistance and refusal behaviour.

No invented prices, option-chain values or performance figures.

### Research Operations
- Draft, review and approval workflow.
- Versioned research reports and disclosures.
- Role-based access and publication audit trail.
- Performance tracking with transparent methodology.
- Human approval before publication.
- Enable regulated research distribution only after the required registration and compliance controls are in place.

## 5. MVP scope

### P0 — First usable release
1. Market dashboard and instrument search.
2. Watchlists and configurable alerts.
3. VWAP, RSI, moving averages and MACD.
4. Options-chain and OI/IV visualisation, where licensed data permits.
5. Strategy payoff calculator.
6. Historical backtesting with costs and slippage.
7. Data timestamp and provenance display.
8. Authentication, roles and audit events.

### P1 — Product expansion
1. AI copilot grounded in approved market data.
2. Research authoring, review and approval.
3. Disclosures and publication version history.
4. Subscription and feature-entitlement management.
5. Trading journal and portfolio-risk views.

### Explicitly out of MVP
- Automated order execution.
- Unreviewed AI-generated buy/sell calls.
- Guaranteed-return or daily-income marketing.
- Commercial redistribution of exchange/broker data without explicit rights.
- Tick-level institutional infrastructure before demand is validated.

## 6. Regulatory and data boundaries

Regulatory classification depends on actual product functionality, communication, compensation and service model—not on a disclaimer or product label.

Before offering security-specific paid research, recommendations or personalised advice:
- Obtain specialist Indian securities-law advice.
- Determine the applicable SEBI Research Analyst (RA) and/or Investment Adviser (IA) pathway.
- Verify current registration, eligibility, certification, deposit/net-worth, principal officer, supervision, disclosure, recordkeeping, grievance, audit and advertising requirements.
- Ensure research is prepared and approved by appropriately qualified and authorised personnel.
- Assess the applicable retail algorithmic-trading and exchange framework before broker-connected execution.
- Do not present the company as SEBI-registered unless registration has actually been granted.

For market data:
- Use only data sources and historical datasets whose licences permit the intended use.
- Obtain written commercial-use, display and redistribution rights from exchanges or authorised vendors.
- Do not assume broker API access permits redistribution or resale.
- Preserve source, timestamp, instrument mapping and entitlement metadata.
- Enforce vendor entitlements in the application.

The initial public product should focus on analytics and education with careful feature and marketing boundaries. A disclaimer alone does not make a regulated activity permissible.

## 7. Proposed architecture

Start with a modular monolith and separate ingestion workers. Avoid premature microservices, Kafka clusters and Kubernetes.

### Logical flow

Licensed market-data sources  
→ ingestion adapters and validation  
→ canonical instrument/time-series store  
→ quant and analytics services  
→ research workflow and risk controls  
→ API and entitlement layer  
→ web application and AI copilot

### Suggested stack

| Layer | Initial choice |
|---|---|
| Web frontend | To be selected; do not assume Next.js. Keep the UI framework independent of backend services. |
| API/backend | Go for API, identity/entitlements, orchestration and ingestion services |
| Compute/quant engine | Rust for indicators, options calculations, streaming transforms and performance-sensitive analytics |
| Backtesting | Rust event-driven engine with deterministic fills, fees, slippage and point-in-time data controls |
| Primary database | PostgreSQL |
| Time-series extension | TimescaleDB if workload justifies it |
| Cache | Redis |
| Streaming | WebSockets initially |
| AI/RAG | Hosted LLM, pgvector, tool access to validated data; Go orchestration with Rust model/feature services where appropriate |
| Deployment | Docker on managed Azure or AWS services |
| Observability | Structured logs, metrics, traces and alerts |
| CI/CD | GitHub Actions |
| Security | RBAC, MFA for privileged users, secrets management, encryption, backups and audit logs |

## 8. Personalisation, privacy and AI governance

The personalised copilot makes private user context a sensitive product asset. Build privacy and isolation into the data model from the first release.

- Every request must be authenticated and authorised server-side; never trust a user_id supplied by the browser as proof of identity.
- Scope all profile, conversation, memory, saved strategy and portfolio records by tenant and user. Enforce database row-level security and test cross-user access explicitly.
- Apply entitlement checks to market-data tools and retrieval before results reach the model.
- Keep user memory opt-in, inspectable, editable and deletable. Provide a clear memory-off mode.
- Define retention and deletion policies for chat history, logs, backups and derived embeddings; document what deletion can and cannot immediately remove from backups.
- Encrypt data in transit and at rest, protect secrets, minimise collection and restrict staff access.
- Do not use private conversations or portfolio context to train shared models without separate, explicit permission and appropriate safeguards.
- Log tool calls and access decisions without unnecessarily copying sensitive chat content into operational logs.
- Evaluate the assistant for hallucinations, stale data, prompt injection, unsafe financial claims and cross-user data leakage.
- Provide clear disclosures that the copilot is informational and does not replace appropriately regulated advice.

## 9. Security, quality and governance

- Least-privilege service identities and role-based access.
- MFA for privileged and research-approval roles.
- Encrypt data in transit and at rest.
- Centralise secrets; never commit API keys or credentials.
- Maintain immutable or tamper-evident audit events for sensitive actions.
- Track data freshness and source provenance.
- Add rate limits, input validation and abuse monitoring.
- Back up databases and test restoration.
- Separate development, staging and production environments.
- Test calculations against deterministic golden datasets.
- Require human review before any regulated research publication.
- Ensure AI outputs cannot bypass entitlements or approval controls.

## 10. Lean team and operating model

- **Founder & CTO:** Product, architecture, engineering, cloud, security and delivery.
- **Market research lead:** Experienced professional meeting applicable regulatory eligibility for their duties.
- **Quant/data engineer:** Contract initially; data quality, quantitative methods and validation, working with the Go/Rust implementation.
- **Compliance/legal specialist:** External retainer for regulatory scoping and launch review.
- **Growth/community support:** Part-time after product validation.

Hiring an experienced trader alone does not authorise the company to distribute regulated research or investment advice.

## 11. Initial budget envelope

Illustrative ₹8 lakh planning allocation; all amounts are estimates pending vendor quotations and regulatory advice.

| Workstream | Planning amount |
|---|---:|
| MVP development and infrastructure | ₹1,80,000 |
| Market data licensing provision | ₹1,00,000 |
| Compliance, legal and registration provision | ₹1,50,000 |
| Research and quant contractors | ₹1,50,000 |
| Branding, website and initial marketing | ₹60,000 |
| Cloud, APIs and software | ₹40,000 |
| Contingency / working capital | ₹1,20,000 |
| **Total** | **₹8,00,000** |

This is a planning envelope, not a quote or confirmation that regulatory capital/deposit requirements are covered. Confirm data licence and registration costs before committing funds. If needed, reduce MVP scope or increase capital; do not compromise compliance.

## 12. Monetisation hypotheses

Potential software tiers to test with users:
- Starter: ₹299/month.
- Pro: ₹799/month.
- Quant: ₹1,499/month.

Regulated research subscriptions must be separately designed and offered only after the appropriate registration and compliance readiness. These prices are hypotheses, not validated willingness-to-pay or revenue forecasts.

Track:
- Activation and weekly active usage.
- Trial-to-paid conversion, MRR and churn.
- Customer acquisition cost and payback.
- Data and infrastructure cost per active user.
- Research quality, corrections and complaint rate.
- Backtest reproducibility and live-vs-backtest divergence.

Never present hypothetical backtest results as actual client performance.

## 13. Delivery roadmap

### Days 1–15 — Foundation
- Confirm legal entity and working brand availability.
- Commission regulatory scoping.
- Interview target users.
- Obtain data-vendor quotations and permitted-use terms.
- Write product requirements and acceptance criteria.
- Define canonical instruments, sessions and data model.

### Days 16–45 — Data and quant foundation
- Build ingestion adapters for permitted datasets.
- Establish canonical instrument and time-series models.
- Implement validation, provenance, indicators and options analytics.
- Add payoff calculator and backtesting safeguards.

### Days 46–75 — SaaS MVP
- Build dashboard, watchlists and scanners.
- Add authentication, RBAC and audit events.
- Add strategy payoff and analytics screens.
- Add monitoring, backups and deployment pipeline.

### Days 76–105 — AI and research governance
- Build research workflow, review gates and disclosures.
- Add AI explanations grounded in verified data.
- Add publication versioning and audit trail.
- Complete security and data-rights review.

### Days 106–135 — Controlled pilot
- Invite 25–50 users for product feedback.
- Validate usability, data correctness and retention.
- Test willingness to pay for software features.
- Fix reliability and onboarding issues.

### Days 136–180 — Commercial readiness
- Launch permitted SaaS features.
- Launch regulated research only after required approvals and controls are in place.
- Measure acquisition, retention and unit economics.
- Decide whether to expand data coverage or product scope.

Timelines are execution targets; regulatory approvals and vendor onboarding may take longer.

## 14. First engineering backlog

1. Repository conventions, CI, linting, tests and environment configuration.
2. Domain models for exchanges, instruments, sessions, OHLCV bars and provenance.
3. Historical data adapter with licence/source metadata.
4. Indicator library with deterministic unit tests.
5. Options-chain normalisation and analytics.
6. Backtesting engine with fees, slippage and bias controls.
7. Go APIs and service contracts, Rust analytics/backtesting services, and a separately selected web dashboard framework.
8. RBAC, audit logs, observability and deployment.
9. AI copilot after reliable data and access controls exist.
10. Pilot instrumentation, backups, security review and operational runbooks.

## 15. Open decisions

- Confirm legal entity and brand availability.
- Choose Azure or AWS based on cost and operational familiarity.
- Select a licensed data provider after comparing permitted uses and total cost.
- Decide whether the initial public product is analytics-only while RA/IA registration is pursued.
- Confirm research lead credentials and regulatory responsibilities.
- Validate the first customer segment before expanding the roadmap.

## 16. Guiding principle

Build trust before scale. MarketPulse AI should win because the data is reliable, analytics are explainable, risks are visible and the product is useful—not because it promises profits.

---

*This document is a business, product and engineering planning draft, not legal, regulatory or investment advice. Obtain current professional advice before offering regulated services.*

## Competitive research

A dated competitor, market-data, AI, regulatory and go-to-market landscape study for India is maintained in [`research/INDIA_MARKET_LANDSCAPE_2026-12-27.md`](research/INDIA_MARKET_LANDSCAPE_2026-12-27.md). It includes competitor mapping, published pricing snapshots, data-licensing risks, SEBI reference points, product whitespace and an MVP recommendation.


## 17. Updated execution plan — 27 December 2026

The original 180-day roadmap is a broad concept roadmap. The current execution plan is now gated by competitor research, customer validation, market-data licensing and regulatory review. It prioritises a narrow workflow: market context → strategy/payoff analysis → realistic backtesting → paper-trade/journal → review.

The updated 90-day plan, stage exit criteria, spend controls, data-vendor questions, compliance workstream and go/no-go gates are maintained in [planning/UPDATED_EXECUTION_PLAN_2026-12-27.md](planning/UPDATED_EXECUTION_PLAN_2026-12-27.md). Treat this as the active execution plan; the earlier roadmap remains historical context until the plan is revised.


## 18. Deep India market gap analysis — 27 December 2026

The latest competitor research shows that AI screening, options backtesting, broker-linked journals and AI trading coaches are already available. The product thesis has therefore been narrowed to a testable **Evidence Loop**: hypothesis → data/provenance → reproducible backtest → actual fills → post-trade review. See [the deep market gap analysis](research/INDIA_MARKET_GAP_ANALYSIS_2026-12-27.md) and the updated [execution plan](planning/UPDATED_EXECUTION_PLAN_2026-12-27.md). This is a hypothesis to validate with users, not a claim that competitors lack these features.


## 19. Macro–Micro Adaptive Intelligence Engine

MarketPulse will add an evidence-led intelligence layer across global/Indian macroeconomics, sector/company microeconomics, market structure and derivatives positioning. It will detect uncertain market regimes, explain macro-to-sector-to-company transmission, maintain separate sentiment components and personalise relevance using each user's explicit watchlists and saved research. Self-learning is controlled through offline training, point-in-time validation, champion/challenger review, model versioning and rollback—not uncontrolled online self-modification. Personalised security-specific advice remains subject to the applicable SEBI IA/RA framework. See [the detailed architecture](architecture/MACRO_MICRO_ADAPTIVE_INTELLIGENCE_ENGINE.md) and [updated execution plan](planning/UPDATED_EXECUTION_PLAN_2026-12-27.md).


## 20. JEPA research workstream

MarketPulse will evaluate **Joint Embedding Predictive Architecture (JEPA)** as an R&D capability for learning latent representations of market conditions across macro, sector, company, price/volume and derivatives data.

Potential experiments:
- Learn market-state representations and evaluate regime classification.
- Detect unusual changes in market behaviour using latent-space deviations.
- Explore cross-scale relationships between slower macro conditions and faster sector/index behaviour.
- Test whether learned representations improve downstream tasks versus transparent baselines such as HMMs, PCA and conventional supervised models.
- Keep each output explainable through supporting observed features, source timestamps, confidence and counter-evidence.

JEPA is an experimental modelling approach, not a trading signal by itself. Embeddings must not be presented as sentiment scores or probabilities of profit without separately validated downstream models. Use point-in-time datasets, walk-forward/out-of-sample evaluation, regime-specific tests, leakage controls, versioning and rollback.

**Go/Rust implementation direction**
- Go owns ingestion orchestration, APIs, user/tenant boundaries, entitlements and model-serving coordination.
- Rust owns performance-sensitive feature pipelines, numerical workloads and production inference where the selected runtime supports the model.
- Evaluate Rust ML/model tooling such as Burn or Candle for research/training experiments, and ONNX Runtime or another validated Rust-compatible runtime for inference where model export is supported.
- Do not assume every JEPA architecture or research implementation is readily available in Rust. Prove the selected model can be trained, evaluated, exported and served before committing to it.
- The production architecture is Go/Rust-first; Python, FastAPI and Next.js are not the selected stack.

The first JEPA milestone is a small reproducible research benchmark, not a production dependency. Promote it only if it improves measurable outcomes over simpler baselines and remains operationally maintainable.


## 21. End-to-end technical blueprint

The engineering baseline is documented in [architecture/TECHNICAL_BLUEPRINT.md](architecture/TECHNICAL_BLUEPRINT.md). It defines the Go/Rust service split, proposed TypeScript SPA, system boundaries, data model, APIs/events, quantitative engine, JEPA feasibility gate, personalised AI security, compliance, reliability, CI/CD, deployment and staged engineering backlog. The macro–micro intelligence architecture has also been aligned to the Go/Rust direction.


## 22. Agentic workforce and Harness-inspired orchestration

MarketPulse's target operating model defines 12 logical specialist agents under a central Go orchestrator, rolled out in phases (first seven logical workers). It adopts controlled harness improvement, typed task/evidence contracts, deterministic Rust compute, private user scopes and human-approved releases. See [the agentic system architecture](architecture/AGENTIC_SYSTEM_ARCHITECTURE.md) and [updated execution plan](planning/UPDATED_EXECUTION_PLAN_2026-12-27.md).


## 23. Investor personas and suitability

MarketPulse will support explicit investor personas and user preference personalisation, while keeping formal risk profiling and product suitability in a separate deterministic control service. Risk willingness and financial capacity to absorb loss are assessed separately; an "aggressive" self-description is not permission for any high-risk product. Mutual-fund scheme Riskometer is one input, not a complete suitability decision. Personalised scheme-specific advice remains disabled until the applicable Indian regulatory classification, authorisation and controls are confirmed. See [Investor Persona and Suitability Architecture](architecture/INVESTOR_PERSONA_AND_SUITABILITY.md).


## 24. Omnichannel communications

MarketPulse will support a user-controlled notification system across in-app inbox, mobile push, email, SMS, official WhatsApp Business Platform and Telegram Bot. A central Go notification service enforces channel linking, consent, preferences, entitlements, quiet hours, frequency caps, deduplication, audit and delivery status. Rollout begins with in-app/email, then push/SMS, then WhatsApp/Telegram. See [Omnichannel Communication Architecture](architecture/OMNICHANNEL_COMMUNICATION_ARCHITECTURE.md).
