# MarketPulse AI — Technical Blueprint

> **Status:** Architecture baseline for engineering discovery; implementation decisions remain subject to data-vendor, legal, load and JEPA feasibility gates.
> **Market:** India — NSE cash equities and index derivatives first.
> **Architecture constraint:** Go + Rust backend. No Python/FastAPI and no Next.js in the selected production stack.
> **Frontend:** TypeScript SPA; React + Vite is the proposed default, subject to confirmation.
> **Principle:** Start as a modular monolith with separately deployable workers. Split services only when scale, isolation or team ownership justifies it.

---

## 1. Executive architecture decisions

| Area | Proposed decision | Status |
|---|---|---|
| Backend APIs and platform services | Go | Selected |
| Quantitative and performance-sensitive compute | Rust | Selected |
| Web client | TypeScript SPA; React + Vite candidate | Proposed |
| Frontend framework | Do not use Next.js | Constraint |
| Primary transactional database | PostgreSQL | Proposed |
| Time-series storage | PostgreSQL partitioning initially; benchmark TimescaleDB before adopting | Open |
| Analytical warehouse | Defer ClickHouse until query volume proves need | Deferred |
| Cache and ephemeral state | Redis | Proposed |
| Event transport | In-process interfaces initially; evaluate NATS JetStream when asynchronous fan-out is required | Deferred |
| Raw/immutable data archive | Object storage with Parquet, versioned manifests and checksums | Proposed |
| AI orchestration | Go service calling approved tools and model endpoints | Selected direction |
| JEPA | Rust-first research feasibility track; not a production dependency yet | Experimental |
| Deployment | Docker containers on managed cloud services | Proposed |
| Orchestration | No Kubernetes in initial MVP | Deferred |
| CI/CD | GitHub Actions | Proposed |
| Infrastructure as code | Terraform or OpenTofu; choose one | Open |

These decisions intentionally avoid a premature microservice estate. The first implementation should be a well-separated Go application, Rust compute crates/services, ingestion workers and a web client.

## 2. Product scope and system boundaries

### Initial product capabilities

1. Market overview for supported Indian indices and instruments.
2. Instrument search, watchlists and user-configured alerts.
3. Historical and permitted real-time market data.
4. Equity technical analytics and market breadth.
5. Options-chain, open-interest and volatility analytics where data rights permit.
6. Strategy payoff and realistic historical simulation.
7. Hypothesis, experiment and evidence records.
8. Paper-trade journal and broker-file import/reconciliation.
9. Private, user-scoped AI copilot grounded in approved data.
10. Macro, sector and company intelligence, introduced in stages.
11. Research authoring and approval workflow, subject to regulatory permissions.
12. Subscription, entitlements, support and audit operations.

### Explicit non-goals for the first release

- Automated order execution.
- Unreviewed security-specific buy/sell/hold recommendations.
- Exchange-data redistribution without written commercial rights.
- Tick-level institutional trading infrastructure.
- A general-purpose social network or copy-trading marketplace.
- Production dependence on JEPA before independent validation.
- Multi-asset or international expansion before the Indian-market workflow is proven.

### Trust boundary

The model is never the system of record for prices, holdings, permissions, calculations or regulatory approval. Those are owned by deterministic services and governed data stores. LLMs may explain approved tool results; they may not invent missing data or bypass authorization.

## 3. Logical architecture

```mermaid
flowchart TB
  U[Browser / TypeScript SPA] --> EDGE[HTTPS Edge / WAF / Rate Limits]
  EDGE --> API[Go API and Identity Boundary]
  API --> AUTH[Identity and Entitlements]
  API --> APP[Go Application Modules]
  APP --> PG[(PostgreSQL)]
  APP --> REDIS[(Redis)]
  APP --> OBJ[(Object Storage / Parquet)]
  ING[Go Ingestion Workers] --> VALID[Validation and Normalisation]
  VALID --> PG
  VALID --> OBJ
  APP --> QAPI[Rust Quant Interface]
  QAPI --> QENG[Rust Analytics and Backtest Engine]
  QENG --> PG
  APP --> AI[Go AI Orchestrator]
  AI --> TOOLS[Approved Data / Quant Tools]
  AI --> LLM[Approved Model Provider]
  APP --> NOTIFY[Notification Worker]
  APP --> AUDIT[Audit Events]
  AUDIT --> PG
  OPS[Observability / Model Governance] -. monitors .-> API
  OPS -. monitors .-> ING
  OPS -. monitors .-> QENG
  OPS -. monitors .-> AI
```

### Runtime components

- **Web client:** user experience only; never a trusted authorization boundary.
- **Go API:** authentication integration, request validation, authorization, application workflows, API contracts and orchestration.
- **Go workers:** scheduled source polling, ingestion coordination, notifications, reconciliation and report workflows.
- **Rust compute:** deterministic indicators, options calculations, portfolio/risk calculations and backtesting.
- **AI orchestrator:** converts user questions into allowlisted, typed tool calls and grounded responses.
- **Data stores:** PostgreSQL for transactional state and canonical records; object storage for raw immutable source files and large historical datasets; Redis for short-lived cache and coordination.
- **Governance:** audit, data quality, model registry, release approvals, incident monitoring and rollback.

## 4. Go and Rust responsibility split

### Go owns

- HTTP APIs and versioning.
- Authentication integration and server-side authorization.
- User, organisation and subscription lifecycle.
- Entitlements and market-data access checks.
- Watchlists, alerts, saved research and journal workflows.
- Ingestion scheduling and source adapters where networking/IO dominates.
- AI tool orchestration and provider abstraction.
- Notification and billing integration.
- Admin, compliance and audit workflows.
- Workflow coordination and service health endpoints.

### Rust owns

- Canonical numerical types and time-series transformations.
- Technical indicator calculations.
- Options-chain normalisation and derived analytics.
- Greeks and payoff calculations, with independently verified formulas.
- Backtesting event loop and execution simulation.
- Portfolio exposures, drawdown and risk statistics.
- High-throughput feature generation.
- JEPA inference or training experiments only after runtime/library feasibility is proven.

### Go–Rust integration

Start with a versioned interface, not shared database writes.

- For an in-process deployment, expose Rust functionality through a narrow C ABI or a Go-compatible binding only where memory ownership and crash isolation are understood.
- For independently scaled compute, use gRPC with Protocol Buffers and explicit deadlines, retries and idempotency.
- Keep the same domain request/response schemas regardless of transport.
- Rust compute receives validated inputs and returns deterministic outputs plus calculation metadata.
- Go remains responsible for user authorization, persistence and audit.
- Do not allow the Rust engine to make entitlement decisions.

**Initial recommendation:** Use gRPC between Go and Rust if the compute engine is a separate process. This provides language-neutral contracts and failure isolation. Benchmark before choosing in-process bindings for hot paths.

## 5. Frontend blueprint

### Proposed choice

A TypeScript single-page application, with React + Vite as the leading candidate. This avoids Next.js and keeps frontend deployment independent of the Go API.

### UI modules

- Market overview and index context.
- Instrument explorer and search.
- Watchlists and alerts.
- Equity analytics and chart workspace.
- Options chain and strategy payoff.
- Quant experiment workspace.
- Evidence cards and experiment history.
- Paper-trade journal and broker import.
- Personal AI assistant.
- Macro/sector/company intelligence.
- Account, subscription, privacy and notification settings.
- Admin/research governance console behind privileged roles.

### Frontend rules

- API-generated types from OpenAPI/Protobuf contracts; avoid duplicated handwritten DTOs.
- Do not place provider secrets, broker credentials or market-data keys in the browser.
- Treat all browser state as untrusted.
- Use secure, HttpOnly, SameSite cookies where compatible with the identity design; protect state-changing requests against CSRF.
- Do not store long-lived access tokens in localStorage.
- Use WebSocket/SSE only for explicitly entitled streams; reconnect with backoff and resynchronise from a server cursor.
- Provide data freshness, delayed/live status and exchange timestamp visibly.
- Accessible keyboard navigation, responsive layout and clear empty/error states.
- Use feature flags for staged release.

## 6. Service/module boundaries

Begin as a modular Go application with clear packages and internal interfaces. These are logical boundaries, not a mandate to deploy every module separately.

| Module | Primary responsibilities | Owner |
|---|---|---|
| Identity | Login integration, sessions, MFA hooks, account recovery | Go |
| Tenant and entitlement | Plans, roles, feature/data permissions | Go |
| Instrument master | Exchange symbols, tokens, expiry, lot size, mappings | Go + PostgreSQL |
| Data ingestion | Vendor adapters, schedules, raw payload capture | Go workers |
| Data quality | Validation, deduplication, gap detection, quarantine | Go + Rust where compute-heavy |
| Market data | Canonical bars, quotes, sessions and provenance | Go + PostgreSQL/object store |
| Quant engine | Indicators, options calculations, backtesting | Rust |
| Experiment service | Hypotheses, configurations, run IDs and evidence cards | Go |
| Journal and reconciliation | Paper trades, broker imports, fill and charge matching | Go + Rust calculations |
| Macro intelligence | Economic releases, revisions, source provenance | Go workers |
| Research workflow | Draft, review, approval, publication and corrections | Go |
| AI copilot | Tool selection, context assembly, model calls, citations | Go |
| Personal memory | User-scoped preferences, conversations and saved context | Go + PostgreSQL |
| Notification | Alert rules, delivery preferences and retries | Go workers |
| Billing | Subscription state, payment provider integration, invoices | Go |
| Audit and governance | Sensitive action events, model approvals, access trace | Go |
| Admin and support | User support, incidents, complaints and operations | Go |

Extract a module into a separate service only when it needs independent scaling, security isolation, release cadence or ownership.

## 7. Data architecture

### Storage responsibilities

| Store | Data | Rules |
|---|---|---|
| PostgreSQL | Users, entitlements, instruments, canonical metadata, experiments, journals, alerts, audit references | Transactional source of truth |
| PostgreSQL partitions | OHLCV and time-series records initially | Partition by exchange/instrument/time strategy after workload testing |
| Object storage | Raw vendor payloads, immutable source files, Parquet history, model artifacts | Versioning, encryption, checksums and lifecycle policies |
| Redis | Cache, short-lived coordination, rate-limit counters | Never sole source of truth |
| Vector index | Approved research and user-scoped semantic memory | Optional; tenant/user filters enforced server-side |
| Analytical store | Aggregations and large scans | Add only after PostgreSQL benchmarks show a real bottleneck |

### Data zones

1. **Raw:** original licensed source payload, unmodified, with receipt timestamp and checksum.
2. **Validated:** schema-checked, deduplicated and quarantined where invalid.
3. **Canonical:** normalised instrument, units, timestamps, exchange session and corporate-action-adjusted views.
4. **Feature:** derived indicators, factors and model inputs with code/version provenance.
5. **Serving:** approved aggregates and API-ready projections.
6. **Research snapshot:** immutable point-in-time dataset reference used by each experiment or published analysis.

Never overwrite the original raw record. Corrections and revisions create new versions with lineage to prior values.

### Canonical market data fields

At minimum, preserve:

- exchange, segment, instrument_id and source instrument token;
- symbol, ISIN where applicable, instrument type and underlying;
- event_time, exchange_time, source_time and received_at;
- interval, open, high, low, close, volume and turnover;
- currency, unit, adjustment state and corporate-action reference;
- source/vendor, licence class, entitlement class and source message ID;
- validation status, revision number and ingestion batch ID.

Use UTC internally for event timestamps and preserve the exchange-local trading date/session explicitly. Never assume a calendar day is a trading session.

### Point-in-time correctness

- Store publication time separately from reference period for macro releases.
- Preserve original, provisional, revised and final values.
- Align features to when information became publicly available.
- Model corporate actions and historical instrument changes.
- Prevent future data from entering past backtests.
- Record source corrections and the time each correction became known.

### Data quality controls

- Schema and type validation.
- Duplicate and out-of-order detection.
- OHLC consistency checks.
- Missing interval and stale feed detection.
- Volume/price outlier checks with quarantine, not silent deletion.
- Contract master and expiry consistency.
- Reconciliation of vendor totals where available.
- Daily completeness and freshness reports.
- Replayable ingestion batches.

## 8. Core domain model

The first database design should include these logical entities. Exact columns and indexes belong in reviewed migrations.

### Identity and commercial

- `users`
- `organisations` (optional multi-user tenant support)
- `memberships`
- `roles`, `permissions`
- `plans`, `subscriptions`, `entitlements`
- `consents`, `privacy_requests`
- `notification_preferences`

### Instruments and data

- `exchanges`
- `instruments`
- `instrument_identifiers`
- `instrument_lifecycle_events`
- `corporate_actions`
- `trading_sessions`
- `market_data_sources`
- `data_licences`
- `data_entitlements`
- `ingestion_batches`
- `data_quality_events`
- `ohlcv_bars`, `quotes`, `option_snapshots`
- `macro_series`, `macro_observations`, `macro_revisions`

### Research and quant

- `hypotheses`
- `strategy_definitions`
- `strategy_versions`
- `experiment_runs`
- `experiment_data_snapshots`
- `experiment_metrics`
- `experiment_artifacts`
- `paper_orders`, `paper_fills`
- `broker_imports`, `broker_trades`, `broker_fills`
- `reconciliation_items`
- `research_documents`, `research_versions`, `research_reviews`

### AI and governance

- `conversations`
- `messages`
- `user_preferences`
- `user_memories`
- `model_registry`
- `model_evaluations`
- `model_deployments`
- `prompt_versions`
- `tool_invocations`
- `audit_events`
- `incidents`, `complaints`, `support_cases`

Every user-owned record must carry an ownership key and be protected by server-side authorization and database-level isolation. Decide whether `tenant_id` is required from day one; never retrofit it casually after private data has accumulated.

## 9. API and event contracts

### API standards

- REST/JSON for browser-facing APIs; version under `/api/v1`.
- OpenAPI specification generated and checked in CI.
- Protobuf/gRPC for Go–Rust compute calls if deployed separately.
- RFC 3339 timestamps, explicit currency and units.
- Stable error envelope with machine-readable code, human-readable message and trace ID.
- Pagination with opaque cursors for large histories.
- Idempotency keys for payment, import and long-running run-submission operations.
- Request IDs and trace propagation across workers.
- Explicit rate limits and entitlement failures.

### Example endpoints

| Method | Endpoint | Purpose |
|---|---|---|
| GET | `/api/v1/market/overview` | Market summary |
| GET | `/api/v1/instruments` | Search entitled instruments |
| GET | `/api/v1/instruments/{id}/bars` | Historical bars |
| GET | `/api/v1/options/{underlying}/chain` | Entitled options chain |
| POST | `/api/v1/watchlists` | Create watchlist |
| POST | `/api/v1/experiments` | Create experiment |
| POST | `/api/v1/experiments/{id}/runs` | Start backtest |
| GET | `/api/v1/experiments/{id}/runs/{runId}` | Retrieve run result |
| POST | `/api/v1/journal/imports` | Import broker file |
| GET | `/api/v1/evidence/{id}` | Retrieve evidence card |
| POST | `/api/v1/assistant/messages` | Submit copilot message |
| GET | `/api/v1/assistant/conversations` | List private conversations |
| GET | `/api/v1/account/entitlements` | Current entitlements |

These are proposed contracts, not implemented endpoints.

### Long-running work

Backtests, imports and document processing should be asynchronous:

1. API validates identity, permission, payload and idempotency key.
2. API creates a durable job/run record.
3. Worker claims the job using a lease or queue.
4. Worker writes progress and terminal state.
5. Client polls or receives an authorised notification.
6. Retry only idempotent steps; record attempts and failures.

### Event envelope

Use a common event envelope with:

- event_id;
- event_type and schema_version;
- occurred_at and recorded_at;
- producer and correlation_id;
- tenant_id/user_id only when required and permitted;
- payload reference or validated payload;
- trace_id and idempotency key.

Do not put secrets, full private chat content or unnecessary personal data into broad event topics.

## 10. Rust quantitative engine contract

### Required modules

1. Calendar and session engine.
2. Instrument and contract metadata.
3. OHLCV and quote validation.
4. Indicator library.
5. Options chain and Greeks.
6. Strategy payoff calculator.
7. Event-driven backtest engine.
8. Fill and transaction-cost simulator.
9. Portfolio and risk analytics.
10. Feature-generation library.

### Determinism requirements

Every run must persist:

- experiment_id and run_id;
- strategy definition and immutable version;
- input data snapshot IDs and checksums;
- instrument/contract master version;
- code build/version and engine version;
- parameter values and random seed if relevant;
- timezone, calendar and corporate-action policy;
- fees, taxes, slippage, spread and fill assumptions;
- missing-data and rejected-order policy;
- metrics, warnings and output artifact checksums.

A rerun with the same inputs, versions and seed should produce identical results within documented numerical tolerances.

### Backtest correctness gates

- No look-ahead or survivorship leakage.
- No use of revised data before its publication time.
- Realistic bid/ask and liquidity assumptions.
- Explicit order timing and fill logic.
- Expiry, lot-size and contract lifecycle handling.
- Costs and taxes appropriate to the historical period.
- Out-of-sample and walk-forward evaluation.
- Benchmark and sensitivity analysis.
- Multiple-testing and strategy-selection bias assessment.
- Independent golden datasets and formula tests.

A backtest is a simulation, not proof of future performance.

## 11. Macro–micro intelligence and sentiment

### Pipeline

1. Source register and licence/terms review.
2. Scheduled ingestion from official and licensed sources.
3. Document parsing and entity linking.
4. Fact extraction with citations and source spans.
5. Revision-aware structured economic/company observations.
6. Macro-to-sector-to-company exposure graph.
7. Independent sentiment and regime features.
8. User relevance calculation from explicit preferences.
9. Evidence-backed summaries and alerts.
10. Human correction and model-quality feedback.

### Separate signals

Do not collapse all market intelligence into one unexplained score. Keep separate components for:

- macro surprise;
- central-bank/policy tone;
- news/event sentiment;
- company fundamentals and earnings revisions;
- market breadth, momentum and volatility;
- derivatives positioning;
- user-specific relevance.

Every output includes source, timestamp, freshness, method/version, confidence or sample size, uncertainty and counter-evidence. An options positioning metric is not automatically a directional forecast.

## 12. JEPA and model research architecture

### Role

JEPA is an experimental representation-learning workstream. It may learn latent states from sequences of market and macro features, but an embedding is not itself a buy/sell signal, sentiment score or probability of profit.

### Candidate experiments

- Market-state representation learning.
- Regime classification using downstream supervised labels.
- Latent-space anomaly detection.
- Cross-scale representation between macro, sector and index sequences.
- Compare predictive usefulness with HMM, PCA and simpler time-series baselines.

### Rust-first feasibility gate

The production constraint is Go/Rust, with no Python/FastAPI application services. JEPA training ecosystem maturity is a separate technical risk.

1. Select one small JEPA architecture and a permitted, point-in-time dataset.
2. Test whether Rust-native libraries (for example Burn or Candle) support the required operations and training loop.
3. Verify numerical stability, checkpointing, batching, accelerator support and reproducibility.
4. Export a stable model artifact and test Rust inference.
5. Benchmark inference latency, memory, throughput and model quality.
6. Compare against simple baselines and require measurable improvement.
7. If the Rust-native path is not viable, stop or revisit the constraint explicitly with the founder; do not quietly introduce Python into production.

No JEPA model reaches production without model card, dataset lineage, evaluation report, approval, monitoring and rollback.

## 13. Personalised AI copilot

### Request flow

1. Authenticate the user and resolve tenant on the server.
2. Load current entitlements and consented personal context.
3. Classify intent and select from an allowlisted tool catalogue.
4. Validate every tool argument and re-check permissions at execution.
5. Retrieve licensed market data and private user data in separate scoped paths.
6. Execute deterministic Go/Rust tools.
7. Assemble evidence with source, timestamp, freshness and calculation version.
8. Ask the model to explain only the supplied evidence.
9. Validate response structure and prohibited claims.
10. Persist the conversation under the correct user scope and record necessary audit metadata.

### Tool catalogue

- instrument_lookup;
- market_overview;
- historical_bars;
- technical_indicators;
- options_chain;
- options_greeks;
- strategy_payoff;
- backtest_run and backtest_result;
- macro_release_lookup;
- company_filing_lookup;
- user_watchlist_lookup;
- user_experiment_lookup;
- journal_summary.

Each tool has a strict input/output schema, timeout, entitlement requirement, audit policy and data freshness contract.

### Privacy boundaries

- Never trust a browser-supplied user ID.
- Enforce tenant/user scope in service queries and PostgreSQL row-level security.
- Scope vector search by user and tenant before retrieval.
- Keep shared market knowledge separate from private user memory.
- Provide opt-in memory, inspect/correct/delete and memory-off mode.
- Define retention for messages, logs, embeddings, backups and vendor processing.
- Do not train shared models on private user conversations without separate explicit permission and safeguards.
- Test cross-user isolation as a release-blocking security property.

### Response contract

Every market answer should separate:
- observed facts;
- calculated metrics;
- model interpretation;
- hypothetical scenario;
- unknowns and stale/missing data;
- source and timestamp;
- why it is relevant to the user's selected interests.

Personalised security-specific advice and paid research must remain gated by the applicable Indian regulatory framework and professional legal review.

## 14. Security architecture

### Identity and authorization

- Use a mature identity provider or a carefully reviewed OIDC implementation.
- MFA for privileged, research and finance roles.
- Short-lived sessions and secure cookie settings.
- RBAC plus resource-level ownership checks.
- Server-side entitlement enforcement on every protected API and tool.
- Break-glass access with explicit approval and audit.

### Application and data security

- TLS in transit and encryption at rest.
- Managed secrets/KMS; never commit credentials.
- Least-privilege service identities.
- Network segmentation and private database access.
- Parameterised SQL and strict input validation.
- CSRF, XSS, SSRF and injection protections.
- Dependency, container and secret scanning in CI.
- Signed builds/artifacts where practical.
- Redacted logs and restricted production data access.
- Backup encryption and restore testing.

### AI-specific security

- Treat retrieved documents and user uploads as untrusted data.
- Prompt injection cannot grant tools or permissions.
- Tool allowlists; no arbitrary SQL, shell or unrestricted browsing tools.
- Validate tool arguments and outputs.
- Limit context and output sizes.
- Prevent sensitive data in logs and model-provider requests unless approved.
- Test data exfiltration, cross-tenant retrieval and indirect prompt injection.

## 15. Compliance and market-data governance

This is a design workstream and launch gate, not a disclaimer exercise.

- Obtain written Indian securities-law advice on classification of analytics, alerts, research, scoring, chatbot and personalised functionality.
- Confirm applicable SEBI RA/IA registration and eligibility before regulated services are offered.
- Build required disclosures, approval, recordkeeping, grievance and audit workflows based on counsel's advice.
- Obtain commercial data rights for storage, display, derived analytics, AI processing, export and redistribution separately.
- Enforce vendor licence and user entitlements in APIs, exports, alerts and AI retrieval.
- Maintain source lineage and evidence of permitted use.
- Keep a legal register of applicable requirements and owners.
- Do not claim registration, approval or exchange partnership unless formally granted.

## 16. Reliability, observability and disaster recovery

### Observability

- Structured logs with trace_id, request_id and service version.
- Metrics for API latency/error rate, queue depth, ingestion lag, data freshness, job failures and model latency.
- Distributed tracing across Go API, workers and Rust compute.
- Dashboards for vendor feed status, market-session completeness and data-quality failures.
- Alerts for stale data, entitlement failures, reconciliation backlog and unusual access.
- Audit logs separate from ordinary debug logs.

### Initial service objectives (targets to validate)

| Measure | Initial target |
|---|---|
| Monthly availability for core web/API | 99.5% pilot target |
| API p95 latency excluding long jobs | Under 500 ms for common reads |
| Data freshness | Display actual source/vendor SLA and observed lag; do not promise a universal number |
| Backtest completion | Job-based; publish runtime distribution after benchmark |
| Recovery point objective | Define per data class; target 15 minutes for transactional state only if affordable |
| Recovery time objective | Target 4 hours for core service, subject to tested design |

These are proposed engineering targets, not existing service guarantees.

### Failure behaviour

- If market data is stale, label it and disable dependent claims/alerts where necessary.
- If a vendor feed fails, preserve last-known data with clear timestamp and degraded status.
- If the model provider fails, core deterministic analytics must continue.
- If Rust compute is unavailable, queue or fail the job clearly; do not substitute an unvalidated calculation.
- If a notification fails, retry with bounded backoff and dead-letter handling.
- Restore backups in a non-production environment on a defined schedule.

## 17. CI/CD and engineering quality

### Repository structure proposal

```text
marketpulse-ai/
  apps/
    web/                    # TypeScript SPA (React + Vite candidate)
  services/
    api-go/                 # Go HTTP API and application modules
    workers-go/             # ingestion, alerts, reconciliation workers
    quant-rust/             # Rust compute service
    ai-orchestrator-go/     # AI orchestration and approved tools
  libs/
    contracts/              # OpenAPI, Protobuf, JSON schemas
    domain/                 # shared domain specifications
  migrations/
    postgres/
  data/
    schemas/
    fixtures/
  models/
    cards/
    evaluations/
  infra/
    docker/
    terraform/
    environments/
  docs/
    architecture/
    runbooks/
    security/
  tests/
    contract/
    integration/
    golden/
    security/
```

This is a target layout; adopt incrementally and do not move existing repository files without a separate migration decision.

### CI pipeline

1. Formatting and lint checks for Go, Rust and TypeScript.
2. Unit tests and deterministic golden tests.
3. API/schema compatibility checks.
4. Go–Rust contract and integration tests.
5. Database migration validation.
6. Dependency, secret, container and static security scans.
7. Build immutable container artifacts.
8. Deploy to staging with smoke tests.
9. Approval gate for production.
10. Post-deploy health check and rollback path.

### Testing layers

- Unit tests for domain rules and formulas.
- Golden tests for indicators, Greeks, payoff and backtest fills.
- Property-based tests for numeric and time-series invariants.
- Contract tests for REST, gRPC and events.
- Integration tests with isolated databases and fake vendor feeds.
- Replay tests for ingestion and market sessions.
- Time-series leakage and reproducibility tests.
- Security tests for cross-user access and entitlement bypass.
- Load tests for market open, expiry and alert bursts.
- Disaster recovery and restore tests.

## 18. Cloud and deployment strategy

### Initial deployment

- One managed cloud environment in a suitable India region, subject to data residency, vendor and legal requirements.
- Containerised Go API, Go workers and Rust compute.
- Managed PostgreSQL with automated backups.
- Managed Redis only if needed by the first workload.
- Object storage with encryption, versioning and lifecycle rules.
- Managed secrets and key management.
- WAF/edge protection and central monitoring.
- Separate development, staging and production accounts/projects.

### Avoid initially

- Kubernetes unless deployment/scale complexity justifies it.
- Kafka unless throughput, replay and multi-consumer requirements justify it.
- Microservices for every domain module.
- Multi-region active-active.
- GPU fleet before JEPA benchmark and business case.
- Expensive tick storage without proven customer demand and licence economics.

## 19. Commercial and operations modules

A production SaaS also needs:

- Subscription lifecycle and payment-provider integration.
- Invoice, tax and refund handling reviewed by finance/legal specialists.
- Plan and feature entitlements.
- Customer onboarding and product education.
- Support tickets and service-status page.
- Complaint and grievance workflow appropriate to the business model.
- Research corrections and withdrawal workflow.
- Consent, privacy requests and data deletion operations.
- Usage metering and cost allocation.
- Vendor contract, licence renewal and outage register.
- Incident response, escalation and customer communications.

## 20. Delivery sequence and exit gates

### Gate 0 — Foundation

Deliver:
- Confirmed user segment and first use case.
- Regulatory classification memo and data-vendor use matrix.
- Go/Rust/frontend decision record.
- Domain model and API contracts.
- Development environment, CI and basic observability.

Exit only when no unresolved legal/data-rights blocker prevents the selected pilot workflow.

### Gate 1 — Data and deterministic quant proof

Deliver:
- Instrument master and market calendar.
- Permitted historical data ingestion.
- Raw/validated/canonical zones.
- Data-quality dashboard.
- Rust indicators, payoff and first backtest slice.
- Golden test suite and reproducible experiment record.

Exit only when sample instruments and dates reconcile to trusted references and experiments can be reproduced.

### Gate 2 — Thin usable SaaS

Deliver:
- Login, identity and entitlements.
- Market overview, search and watchlists.
- Historical chart and selected analytics.
- Experiment creation and result retrieval.
- Audit trail, support path and staging deployment.

Exit only when pilot users can complete the chosen workflow without manual database intervention.

### Gate 3 — Evidence Loop

Deliver:
- Hypothesis and strategy versioning.
- Immutable experiment snapshot.
- Paper journal.
- Broker CSV import and reconciliation for an explicitly supported format.
- Post-trade and regime attribution.
- Evidence card with assumptions and limitations.

Exit only when users can trace an actual or paper trade back to its hypothesis and experiment.

### Gate 4 — Personal AI and macro intelligence

Deliver:
- Private copilot with scoped tools.
- User preferences and consented memory.
- Macro/sector source register and revision-aware ingestion.
- Evidence-linked sentiment/regime outputs.
- AI privacy and factuality evaluations.

Exit only when access isolation, data provenance and stale-data handling pass release tests.

### Gate 5 — JEPA R&D and controlled release

Deliver:
- Reproducible Rust feasibility benchmark.
- Baseline comparison.
- Out-of-sample, regime-specific evaluation.
- Model card, approval, monitoring and rollback.

Exit only when JEPA shows measurable improvement and acceptable operational cost. Otherwise retain simpler validated models.

### Gate 6 — Commercial readiness

Deliver:
- Approved product/legal boundaries.
- Vendor licences and entitlements in production.
- Billing, support, complaint and privacy operations.
- Security review, backups and restore evidence.
- Pricing and retention evidence from real users.

No stage is complete merely because code has been merged.

## 21. Initial engineering backlog

### P0 — must be resolved before broad implementation

- [ ] Confirm frontend framework and UI component strategy.
- [ ] Decide identity provider and tenant model.
- [ ] Finalise market-data vendors, commercial rights and source SLAs.
- [ ] Define instrument, contract, session and corporate-action schemas.
- [ ] Define canonical timestamps and point-in-time policy.
- [ ] Define Go–Rust contracts and error semantics.
- [ ] Create PostgreSQL migrations and ownership/RLS tests.
- [ ] Build one replayable ingestion adapter.
- [ ] Build Rust golden-tested indicator/payoff slice.
- [ ] Build reproducible backtest run metadata.
- [ ] Establish CI, secrets, staging and observability.
- [ ] Obtain written regulatory product-boundary advice.

### P1 — first usable product

- [ ] Identity, account and entitlement modules.
- [ ] Market overview, search and watchlists.
- [ ] Historical charting and selected analytics.
- [ ] Async backtest jobs and evidence cards.
- [ ] Audit, notifications and support workflows.
- [ ] Backup and restore runbook.

### P2 — differentiated workflow

- [ ] Paper journal and broker CSV import.
- [ ] Fill/charge reconciliation.
- [ ] Regime attribution and research provenance.
- [ ] Macro and company intelligence pipeline.
- [ ] Private AI copilot with scoped tools.
- [ ] Subscription and billing integration.

### P3 — research expansion

- [ ] JEPA Rust feasibility and baseline benchmark.
- [ ] Model registry and champion/challenger.
- [ ] Advanced options analytics.
- [ ] More broker formats and market segments.
- [ ] Additional instruments only after licensing and customer validation.

## 22. Architecture decisions still requiring founder approval

1. React + Vite or another TypeScript SPA framework.
2. Managed OIDC identity provider versus a self-managed identity service.
3. Cloud provider and India region.
4. PostgreSQL partitioning versus TimescaleDB after benchmark.
5. gRPC process boundary for Rust compute.
6. NATS introduction trigger and event retention requirements.
7. Tenant model: individual accounts only initially or organisation workspaces too.
8. Supported broker import formats for the first release.
9. Data-vendor shortlist and permitted-use matrix.
10. Whether JEPA must be trained entirely in Rust or Rust inference is sufficient for the first research gate.

## 23. Definition of production readiness

MarketPulse is not production-ready until:

- User identity and data isolation are independently tested.
- Data source rights and entitlements are documented and enforced.
- Market data freshness and failures are visible.
- Quant calculations pass golden, property and reproducibility tests.
- Backtest assumptions are explicit and point-in-time correct.
- AI tools cannot bypass access controls or fabricate missing facts.
- Model releases are versioned, evaluated, approved and reversible.
- Sensitive actions are audited.
- Backups have been restored successfully in a test.
- Incident, support, privacy and complaint workflows are staffed.
- Regulatory counsel has approved the actual launch functionality and communications.

---

## Final principle

Build the evidence and trust infrastructure before adding more predictive models. Go should own the platform and control plane; Rust should own deterministic quantitative compute. JEPA is a research hypothesis to test, not a promise to users. The first commercial product should be narrow, reproducible, licensed and dependable.


## 24. Agentic workforce architecture

The 12-role specialist workforce, task/evidence protocol, Go orchestration plane, Rust compute boundary, Harness-inspired Propose–Probe–Compose improvement loop, privacy model and phased activation are specified in [architecture/AGENTIC_SYSTEM_ARCHITECTURE.md](AGENTIC_SYSTEM_ARCHITECTURE.md). The workforce is a logical design, not a requirement to deploy 12 separate services or models. Begin with a small number of bounded workers and expand only when evaluation justifies it.


## 25. Investor persona, risk profile and suitability

MarketPulse separates product personas and user-stated preferences from formal client risk profiling and product suitability. A user's self-described "high-risk" persona is not proof that a particular mutual fund or security is suitable.

A deterministic Risk Profile & Suitability Service owns questionnaire versions, risk willingness/capacity, goals, horizon, liquidity, relevant financial circumstances, product knowledge, consent, suitability rules and audit. The LLM/Personalisation Agent may explain approved outcomes but cannot assign, upgrade or override a formal profile or suitability decision. Missing, conflicting or stale information must trigger clarification, abstention or human review.

Scheme Riskometer is one product-risk input, not the full client suitability assessment. Personalised mutual-fund scheme selection or securities allocation is disabled until Indian securities counsel confirms the applicable IA/RA/distribution classification, registration/authorisation, onboarding, disclosures, recordkeeping and operational controls.

See [Investor Persona, Risk Profiling and Suitability Architecture](INVESTOR_PERSONA_AND_SUITABILITY.md) for the detailed model, workflow, privacy controls and release gates.


## 26. Omnichannel communication and notification platform

MarketPulse will support an in-app inbox, mobile push, email, SMS, official WhatsApp Business Platform and Telegram Bot through one Go-based notification service. A central preference/consent/entitlement gate, template service, scheduler, durable outbox, channel router and verified provider-webhook receiver control all delivery. Agents create typed notification intents only; they cannot call messaging providers directly.

Each user controls linked/verified channels, category consent, cadence, quiet hours, timezone, frequency caps, language and pause/unlink settings. Persona can adapt explanation depth but cannot infer preferences, override quiet hours or change regulated-advice boundaries. WhatsApp uses official business APIs/BSPs; Telegram accounts are linked with short-lived challenges; Indian SMS requires applicable DLT/template/consent compliance review. Use idempotent at-least-once delivery, deduplication, bounded retries and cost controls. Keep sensitive financial data out of SMS and lock-screen text by default.

Rollout: P0 in-app/email; P1 push/SMS; P2 WhatsApp/Telegram; P3 intelligent digests and relevance throttling. Full design: [Omnichannel Communication Architecture](OMNICHANNEL_COMMUNICATION_ARCHITECTURE.md).
