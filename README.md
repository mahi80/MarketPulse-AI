# MarketPulse AI — Product & Engineering Blueprint

> **Status:** Initial concept and architecture  
> **Market:** India — NSE equities, Nifty, Bank Nifty and F&O  
> **Positioning:** Research-led market intelligence and AI-powered analytics for retail investors and active traders  
> **Initial capital planning assumption:** ₹5–10 lakh; target lean MVP

## 1. Product vision

MarketPulse AI is intended to be a trustworthy market-research and trading-intelligence platform. It should help users understand market conditions, explore quantitative evidence, evaluate strategies and manage risk.

It must not be another stock-tips channel. Its differentiation:
- Reliable, timestamped and properly licensed market data.
- Explainable technical and derivatives analytics.
- Reproducible backtesting with realistic costs and slippage.
- AI explanations grounded in validated data.
- Research governance, transparent methodology and auditability.
- Clear risk communication; no guaranteed-return promises.

## 2. Product pillars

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
- Avoid look-ahead bias, survivorship bias and data leakage.
- Exportable experiment results and reproducible configurations.

### AI Market Copilot
- Natural-language questions about visible, validated market data.
- Explain indicator and options-chain behaviour.
- Summarise approved research material.
- Cite data source and timestamp in answers.
- Abstain when data is missing or stale.
- No invented prices, option-chain values or performance figures.

### Research Operations
- Draft, review and approval workflow.
- Versioned research reports and disclosures.
- Role-based access and publication audit trail.
- Performance tracking with transparent methodology.
- Only enable regulated research distribution after the applicable SEBI registration and compliance requirements are met.

## 3. Regulatory and data boundaries

The regulatory classification depends on actual product functionality, communication, compensation and service model—not on a disclaimer or product label.

Before offering security-specific paid research, recommendations or personalised advice:
- Obtain specialist Indian securities-law advice.
- Determine the applicable SEBI Research Analyst (RA) and/or Investment Adviser (IA) pathway.
- Verify current registration, eligibility, certification, deposit/net-worth, principal officer, supervision, disclosure, recordkeeping, grievance, audit and advertising requirements.
- Ensure research is prepared and approved by appropriately qualified and authorised personnel.
- Assess the applicable retail algorithmic trading and exchange framework before broker-connected execution.

The initial product should focus on analytics and education with careful feature and marketing boundaries. Do not present the company as SEBI-registered unless registration has actually been granted.

Market data:
- Use only data sources and historical datasets whose licences permit the intended use.
- Obtain written commercial-use, display and redistribution rights.
- Do not assume broker API access permits redistribution or resale.
- Preserve source, timestamp, instrument mapping and entitlement metadata.
- Enforce vendor entitlements in the application.

## 4. Proposed architecture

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
| Web frontend | React / Next.js |
| API/backend | Python + FastAPI |
| Quant analytics | NumPy, Pandas, tested indicator modules |
| Backtesting | VectorBT or custom event-driven engine |
| Primary database | PostgreSQL |
| Time-series extension | TimescaleDB if workload justifies it |
| Cache | Redis |
| Streaming | WebSockets initially |
| AI/RAG | Hosted LLM, pgvector, tool access to validated data |
| Deployment | Docker on managed Azure or AWS services |
| Observability | Structured logs, metrics, traces and alerts |
| CI/CD | GitHub Actions |
| Security | RBAC, MFA for privileged users, secrets management, encryption, backups and audit logs |

## 5. MVP scope

### P0 — First usable release
1. Market dashboard and instrument search.
2. Watchlists and alerts.
3. VWAP, RSI, moving averages and MACD.
4. Options-chain and OI/IV visualisation, where licensed data permits.
5. Strategy payoff calculator.
6. Historical backtesting with costs and slippage.
7. Data timestamp/provenance display.
8. Authentication, roles and audit events.

### P1 — Product expansion
1. AI copilot grounded in approved market data.
2. Research authoring, review and approval.
3. Disclosures and publication version history.
4. Subscription and feature-entitlement management.
5. Trading journal and portfolio-risk views.

### Not in MVP
- Automated order execution.
- Unreviewed AI-generated buy/sell calls.
- Guaranteed-return or daily-income marketing.
- Commercial redistribution of exchange/broker data without explicit rights.
- Tick-level institutional infrastructure before demand is validated.

## 6. Security, quality and governance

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

## 7. Lean team

- **Founder & CTO:** Product, architecture, engineering, cloud, security and delivery.
- **Market research lead:** Experienced professional meeting the applicable regulatory eligibility for their duties.
- **Quant/Python analyst:** Contract initially; data quality, analytics and backtesting.
- **Compliance/legal specialist:** External retainer for regulatory scoping and launch review.
- **Growth/community support:** Part-time after product validation.

Hiring an experienced trader does not itself authorise the company to distribute regulated research or investment advice.

## 8. Initial budget envelope

Illustrative ₹8 lakh planning allocation, subject to quotations and regulatory advice:

| Workstream | Amount |
|---|---:|
| MVP development and infrastructure | ₹1,80,000 |
| Market data licensing provision | ₹1,00,000 |
| Compliance, legal and registration provision | ₹1,50,000 |
| Research and quant contractors | ₹1,50,000 |
| Branding, website and marketing | ₹60,000 |
| Cloud, APIs and software | ₹40,000 |
| Contingency / working capital | ₹1,20,000 |
| **Total** | **₹8,00,000** |

These are budget envelopes, not vendor quotations or confirmation that regulatory capital/deposit requirements are covered. Confirm data licence and registration costs before committing funds.

## 9. Monetisation hypotheses

Potential software pricing to validate:
- Starter: ₹299/month.
- Pro: ₹799/month.
- Quant: ₹1,499/month.

Regulated research subscriptions must be separately designed and offered only after the appropriate registration and compliance readiness. These prices are hypotheses, not validated willingness-to-pay or revenue forecasts.

Measure activation, weekly active use, trial-to-paid conversion, MRR, churn, customer acquisition cost, data cost per active user, complaint rate and research correction rate.

## 10. Delivery roadmap

### Days 1–15: Foundation
- Confirm product requirements and initial user segment.
- Obtain compliance scoping.
- Compare licensed data providers and permitted uses.
- Define canonical instruments, sessions and data model.
- Set up repository conventions, CI and environments.

### Days 16–45: Data and quant
- Implement permitted historical data adapters.
- Build validation and provenance.
- Implement indicators and options-chain normalisation.
- Build payoff calculator and backtesting safeguards.

### Days 46–75: SaaS MVP
- Dashboard, watchlists and scanners.
- FastAPI services and React UI.
- Authentication, RBAC and audit events.
- Monitoring, backup and deployment.

### Days 76–105: AI and research governance
- AI copilot grounded in approved data.
- Research authoring and approval workflows.
- Disclosures and publication history.
- Security and data-rights review.

### Days 106–135: Controlled pilot
- Invite 25–50 pilot users.
- Validate correctness, reliability and usability.
- Test willingness to pay for analytics.
- Improve onboarding and support.

### Days 136–180: Commercial readiness
- Launch permitted SaaS features.
- Launch regulated research only after approvals and controls are in place.
- Review unit economics before expanding data coverage.

Timelines are internal targets; regulatory approvals and vendor onboarding may take longer.

## 11. First engineering backlog

1. Repository scaffold, linting, formatting, tests and CI.
2. Domain models: exchanges, instruments, sessions, OHLCV bars and provenance.
3. Historical data adapter and data-quality checks.
4. Deterministic technical-indicator library.
5. Options-chain normalisation and analytics.
6. Backtesting engine with realistic costs and bias controls.
7. FastAPI endpoints and React dashboard.
8. RBAC, audit logging and observability.
9. AI copilot after data quality and entitlement controls are established.
10. Deployment, backups, security review and pilot instrumentation.

## 12. Guiding principle

Build trust before scale. MarketPulse AI should win because the data is reliable, analytics are explainable, risks are visible and the product is useful—not because it promises profits.

*This is a product and engineering planning document, not legal, regulatory or investment advice. Obtain current professional advice before offering regulated services.*
