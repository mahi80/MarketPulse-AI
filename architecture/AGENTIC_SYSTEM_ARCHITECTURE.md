# MarketPulse AI — Agentic System Architecture

> **Status:** Proposed architecture and delivery plan.
> **Implementation constraint:** Go + Rust production stack; no Python/FastAPI services and no Next.js.
> **Design inspiration:** Google's Harness² research repository (https://github.com/google-research/harness2). This document adopts relevant harness-engineering ideas—specialised workers, explicit tools/skills, trace-based evaluation and controlled harness improvement—without making Harness² itself a production dependency.
> **Core principle:** One private copilot per user, supported by a coordinated workforce of specialist agents, deterministic computation services and non-LLM control systems.

---

## 1. Executive decision

MarketPulse will define **12 logical specialist agents**, coordinated by a central orchestrator. These are roles, not 12 independently hosted applications and not 12 different foundation models.

- Agents share a common task protocol, evidence schema, tool registry and evaluation framework.
- Multiple agents may use the same approved LLM with different role instructions and tool permissions.
- Agents are invoked selectively; simple questions should use one or two workers, not the whole workforce.
- Deterministic calculations remain in Go/Rust services. Agents request calculations; they do not invent or approximate their results.
- Identity, entitlements, privacy, compliance policy, audit and approval gates remain deterministic control-plane services outside LLM judgement.
- Every user receives private context through server-enforced scopes. User data is never placed in a global agent memory.

The 12-agent design is the target operating model. The first release activates **seven logical workers**, combining related responsibilities to control cost and complexity.

## 2. The 12-agent workforce

| # | Agent | Responsibility | Typical tools / inputs | Output |
|---:|---|---|---|---|
| 1 | Chief Orchestrator | Understand intent, plan work, delegate, manage dependencies, deadlines and synthesis | Task planner, agent registry, workflow state | Task graph and final response plan |
| 2 | Data Intelligence | Ingest/inspect data, check freshness, quality, lineage and entitlements | Market-data APIs, source registry, quality service | Validated data evidence |
| 3 | Macro Intelligence | Interpret global/Indian macro releases, policy, liquidity and economic surprises | Official-source register, macro observations, release calendar | Macro evidence and transmission hypotheses |
| 4 | Equity & Sector Research | Analyse company filings, results, guidance, fundamentals and sector relationships | Licensed filings/news, company facts, sector graph | Company/sector evidence |
| 5 | Derivatives Intelligence | Interpret options chain, OI, IV, skew, Greeks, expiry and liquidity context | Rust options analytics, licensed derivatives snapshots | Derivatives evidence |
| 6 | Quant Research | Design experiments, request calculations, evaluate strategies and risk | Rust quant engine, experiment store, data snapshots | Reproducible quant evidence |
| 7 | Sentiment & Regime | Combine independent evidence into regime hypotheses and anomaly candidates | Validated features, macro/sector/market evidence | Regime and sentiment components with uncertainty |
| 8 | JEPA Research | Run representation-learning experiments and evaluate latent market-state usefulness | Versioned datasets, feature pipelines, model registry | Research metrics and model artefacts |
| 9 | Personalisation | Retrieve permitted user preferences, product persona, goals, completed profile status, watchlists and saved experiments | User-scoped profile/memory APIs | Private relevance context; never independently assigns formal risk profile or suitability |
| 10 | Research Synthesis | Assemble findings into a coherent, source-linked explanation | Evidence packets from specialist agents | Draft answer/research brief |
| 11 | Verification & Critic | Challenge claims, verify source/time, check calculations and contradictions | Evidence validator, golden tests, source registry | Pass/fail findings and correction requests |
| 12 | Harness Optimisation | Analyse traces and propose improvements to prompts, skills, tool guidance and workflows | Evaluation harness, benchmark corpus, version registry | Candidate harness changes and evaluation report |

### Role boundaries

- Agent 1 is the only normal entry point for multi-step user requests.
- Agents 2–8 are domain specialists and cannot independently publish user-facing advice.
- Agent 9 is the only normal route to retrieve private user context; all underlying APIs still enforce identity and ownership.
- Agent 10 drafts; Agent 11 challenges. Neither can override deterministic policy gates.
- Agent 12 operates offline or in a controlled evaluation environment. It cannot directly rewrite production prompts, tools, policies or model deployments.
- No agent can grant itself new tools, access, data entitlements or permissions.

## 3. Phased activation

### Phase 1 — Seven logical workers

Activate these seven workers for the first agentic pilot:

1. **Orchestrator**
2. **Data Intelligence**
3. **Macro + Equity Research** — combined worker for initial coverage
4. **Market + Derivatives Intelligence** — combined worker for initial market/derivatives analysis
5. **Quant Research**
6. **Personalisation**
7. **Verification + Research Synthesis** — combined worker with separate verify and compose stages

This is seven logical workers, not seven separately hosted services. The combined roles can be split later when their workloads, evaluation needs or release cadence justify it.

### Phase 2 — Ten logical workers

Split the combined Macro/Equity and Market/Derivatives roles into four specialist agents, and separate Verification from Synthesis. Activate Sentiment & Regime. This brings the workforce to ten.

### Phase 3 — Eleven logical workers

Activate JEPA Research as an offline R&D worker after data quality, point-in-time features and baseline evaluation are available. It does not produce production signals by default.

### Phase 4 — Twelve logical workers

Activate Harness Optimisation after sufficient task traces and a stable benchmark set exist. It proposes changes; a human-approved release process promotes them.

Do not create 12 separate LLM deployments or microservices just to satisfy the count. Scale by measured workload.

## 4. Agent interaction and orchestration

### Example workflow

User asks: "Why is the banking sector weakening today, and what does this mean for my Bank Nifty watchlist?"

1. Orchestrator classifies the intent, checks whether the request is informational or asks for regulated personalised advice, and builds a task graph.
2. Entitlement service verifies access to required market data and user context.
3. Data Intelligence retrieves the current market snapshot, timestamps and data-quality state.
4. Macro Intelligence checks relevant RBI/global rates, liquidity and economic releases.
5. Equity & Sector Research checks banking-sector constituents, disclosures and relevant company evidence.
6. Derivatives Intelligence retrieves entitled Bank Nifty options data and calls deterministic Rust calculations.
7. Quant Research requests historical comparisons or a reproducible experiment if useful.
8. Sentiment & Regime evaluates separate evidence components and allows mixed/unknown states.
9. Personalisation retrieves the user's explicit Bank Nifty watchlist and preferred horizon through a private scoped API.
10. Verification checks source timestamps, calculation versions, stale data, contradictory evidence and unsupported claims.
11. Research Synthesis produces the explanation with facts, calculations, interpretation, uncertainty and why the evidence is relevant.
12. Deterministic policy/entitlement gate checks output classification, access and permitted delivery before the response is returned.

The orchestrator may skip any specialist that is not needed. A simple question such as "What is PCR?" should not invoke the whole workforce.

### Workflow diagram

```mermaid
flowchart TD
  U[User] --> O[Go Orchestrator]
  O --> P[Policy and Entitlement Check]
  P --> D[Data Intelligence]
  P --> M[Macro Intelligence]
  P --> E[Equity and Sector Research]
  P --> X[Derivatives Intelligence]
  P --> Q[Quant Research]
  P --> R[Sentiment and Regime]
  P --> C[Private Personalisation]
  D --> V[Verification and Critic]
  M --> V
  E --> V
  X --> V
  Q --> V
  R --> V
  C --> S[Research Synthesis]
  V --> S
  S --> G[Deterministic Output Policy Gate]
  G --> A[Private Copilot Response]
  A --> T[Trace and Evaluation Record]
  T -. offline benchmark only .-> H[Harness Optimisation]
  H -. approved versioned change .-> O
```

The diagram shows a representative full workflow. Actual plans are dynamic and may run independent specialists in parallel.

## 5. Task protocol and evidence contract

Agents communicate through typed task and evidence objects, not unstructured free-form chat.

### Task envelope

Every task includes:

- task_id and parent_task_id;
- trace_id and correlation_id;
- agent_role and task_type;
- objective and bounded context;
- permitted input artifact references;
- expected output schema/version;
- user/tenant scope where required;
- entitlement context reference (not a client-supplied assertion);
- deadline, token/compute budget and retry policy;
- idempotency key;
- policy classification and audit reference.

Illustrative task payload:

```json
{
  "task_id": "task-123",
  "parent_task_id": "task-001",
  "trace_id": "trace-123",
  "agent_role": "derivatives_intelligence",
  "objective": "Analyse the entitled Bank Nifty options snapshot",
  "input_artifacts": ["market-snapshot-001"],
  "expected_output_schema": "DerivativesEvidence.v1",
  "scope_ref": "server-resolved-scope",
  "deadline_ms": 10000,
  "budget": {
    "max_tool_calls": 8,
    "max_model_tokens": 5000
  }
}
```

### Evidence packet

Each specialist returns:

- summary and structured findings;
- facts versus interpretation clearly labelled;
- source IDs, source timestamps and retrieval timestamps;
- data freshness and entitlement provenance;
- calculation/model/tool versions;
- assumptions and limitations;
- confidence or sample size where meaningful;
- counter-evidence and unresolved questions;
- artifact references and checksums;
- status: complete, partial, stale, unavailable or failed.

Evidence is immutable after acceptance; corrections create a new version linked to the prior packet.

### Agent-to-agent communication

- The orchestrator passes task and artifact references, not entire conversation histories.
- Agents may request another task through the orchestrator; they do not create uncontrolled agent swarms.
- The orchestrator enforces maximum depth, fan-out, wall-clock time, model tokens, tool calls and total cost.
- Large data is passed by authorised artifact reference, not copied into prompts.
- Retries use idempotency and bounded backoff.
- A failed specialist produces a clear partial-result state; the system never silently fabricates a substitute result.

## 6. Harness design inspired by Harness²

Reference: https://github.com/google-research/harness2

MarketPulse will implement its own Go/Rust-compatible harness layer. The relevant ideas to adapt are explicit agent instructions, skills, tool guidance, memory, subagents, scripts/plugins, execution traces, evaluation and controlled iterative improvement.

### Harness package per agent

Each agent has versioned:

1. Role definition and objective.
2. System instructions and response contract.
3. Allowed skills and task playbooks.
4. Tool catalogue with typed schemas and permission requirements.
5. Data-source guidance and freshness rules.
6. Memory policy and scope.
7. Runtime limits and failure policy.
8. Evaluation dataset and scoring rubric.
9. Model/provider configuration.
10. Version, owner, approval status and release notes.

### Recursive improvement loop

**Propose → Probe → Compose**

- **Propose:** Analyse failed/inefficient traces and propose one bounded change, such as a clearer instruction, better tool description, extra validation step or skill.
- **Probe:** Replay the original and candidate harness on the same frozen benchmark tasks. Compare correctness, evidence completeness, tool selection, latency, token/cost usage and safety.
- **Compose:** Package the winning candidate into a versioned harness release only if it passes regression and safety thresholds and receives required human approval.

### Two improvement loops

- **Task-level:** Improve the procedure for a recurring task class, such as options-chain explanation or macro-release analysis.
- **System-level:** Improve coordination, routing, tool guidance, context selection and specialist handoffs across many tasks.

### Non-negotiable controls

- No production self-modification.
- No automatic change to permissions, entitlements, compliance rules or financial-risk controls.
- No training on private user conversations without separate explicit permission and safeguards.
- Keep a stable baseline and rollback path.
- Evaluate against frozen and time-separated datasets.
- Require human approval for production harness/model releases.
- Store trace metadata with data minimisation; redact private content from shared evaluation datasets.
- Never reward an agent solely for user engagement, trading frequency or short-term market outcomes.

## 7. Tool and skill registry

Tools are deterministic capabilities with contracts, not agents. Example registry:

| Tool | Owner | Used by | Control |
|---|---|---|---|
| Market snapshot | Go data service | Data, Macro, Sector, Sentiment | Vendor entitlement and freshness |
| Instrument lookup | Go instrument module | All relevant specialists | Supported instrument scope |
| Historical bars | Go data API | Quant, Sentiment, Research | Licensed history scope |
| Options chain | Go data API | Derivatives, Quant | Derivatives entitlement |
| Indicators | Rust quant engine | Quant, Sentiment, Copilot | Deterministic versioned calculation |
| Greeks/payoff | Rust quant engine | Derivatives, Quant | Formula and golden tests |
| Backtest | Rust quant engine | Quant | Async job, immutable run metadata |
| Macro release lookup | Go macro service | Macro, Sentiment | Source provenance and point-in-time |
| Filing lookup | Go research service | Equity, Synthesis | Source rights and document provenance |
| User context lookup | Go personalisation API | Personalisation only | Server identity, consent, RLS |
| Evidence validation | Go verification service | Critic, Orchestrator | Schema and source validation |
| Notification dispatch | Go notification service | Orchestrator | User preferences and quiet hours |

Every tool declares input/output schema, owner, allowed agent roles, entitlement requirements, timeout, retry semantics, audit requirements and data classification.

## 8. Go/Rust implementation architecture

### Go control plane

Go owns:

- orchestrator and workflow state machine;
- agent registry and task scheduler;
- policy and entitlement checks;
- tool registry and typed tool gateway;
- LLM provider abstraction and request budgets;
- memory/context retrieval APIs;
- trace collection and audit events;
- harness versions, evaluation job orchestration and approvals.

### Rust compute plane

Rust owns:

- indicators, Greeks, payoff and backtest calculations;
- high-throughput feature generation;
- deterministic validation routines;
- JEPA inference and research workloads only after feasibility approval.

Agents do not call arbitrary Rust functions. They call registered tools through the Go gateway; the gateway validates identity, scope and schema before invoking the Rust compute interface.

### Storage

- PostgreSQL: tasks, workflow state, agent/harness versions, evidence metadata, evaluations, approvals and user-scoped context.
- Object storage: immutable evidence artifacts, dataset snapshots, evaluation bundles and model artifacts.
- Redis: ephemeral locks, cache and short-lived coordination only.
- Vector retrieval: optional and always filtered by server-derived tenant/user scope.

## 9. Personalisation and privacy

- One private copilot per user, not one globally shared memory.
- Personalisation agent accesses private context only through authenticated server-side APIs.
- Every query enforces user/tenant ownership and consent.
- Shared specialists receive the minimum task context necessary; no broad private profile is broadcast.
- Public/licensed market facts and private user context remain separate until an authorised request combines them.
- User memory is inspectable, editable, deletable and can be disabled.
- Cross-user leakage tests are release-blocking.
- Private user outcomes may personalise that user's retrospective analysis; they do not silently become global training labels.
- Data retention, deletion, backup and model-provider handling must be documented.


## 9A. Investor persona and suitability boundary

The Personalisation Agent may use a user's explicitly selected product persona and consented preferences to tailor education and interface complexity. It must not infer a formal investor risk profile from chat behaviour, trading frequency, age, wealth or engagement.

A separate deterministic **Risk Profile & Suitability Service** owns formal risk questionnaires, versioned scoring rules, profile status, suitability checks, consent, evidence and audit. It assesses willingness to take risk separately from financial capacity to absorb loss, along with objectives, horizon, liquidity, knowledge/experience, assets and liabilities where applicable.

The service is outside the LLM workforce:
- Agents can request an authorised suitability evaluation; they cannot calculate around it or override it.
- Missing, conflicting, stale or unconsented profile information causes abstention or human review.
- Mutual-fund scheme Riskometer is one product-risk input, not a substitute for client profiling or suitability.
- Personalised scheme-specific mutual-fund or securities recommendations are blocked unless legal classification, registration/authorisation, client onboarding and suitability controls have been approved for the actual service.
- The exact requirements for advice, research and distribution must be reviewed by Indian securities counsel; product labels and disclaimers do not determine the legal boundary.

See [Investor Persona, Risk Profiling and Suitability Architecture](INVESTOR_PERSONA_AND_SUITABILITY.md).


## 9B. Notification and channel delivery boundary

Agents may create a typed notification intent containing category, severity, evidence reference, expiry and proposed concise content. They never send Telegram, WhatsApp, SMS, email or push messages directly. The Go Notification Service performs consent, channel verification, entitlement, quiet-hours, frequency, deduplication and content-policy checks before dispatching through provider adapters.

The Personalisation Agent may adapt language/detail using explicit user preferences; it cannot infer consent or increase frequency. Market and research agents cannot turn a model interpretation into an unapproved trade instruction. The Notification Service links users to the authenticated evidence view and keeps sensitive portfolio details out of SMS/lock-screen content by default.

See [Omnichannel Communication Architecture](OMNICHANNEL_COMMUNICATION_ARCHITECTURE.md).

## 10. Safety, regulatory and output controls

- Agents provide research evidence and educational explanations; they do not independently issue regulated personalised security recommendations.
- Deterministic policy services classify product functionality and enforce permitted workflows as reviewed by Indian securities counsel.
- The system must not bypass applicable SEBI RA/IA obligations through agent delegation or disclaimers.
- No autonomous order execution in the initial product.
- The verifier checks citations, source timestamps, stale data, unsupported causal claims, conflicting evidence and calculation provenance.
- If evidence is insufficient or data is stale, the system must say so and abstain from the unsupported conclusion.
- Derivatives positioning, sentiment and JEPA embeddings are not standalone proof of market direction or profit probability.
- Human approval remains mandatory for regulated research publication and production harness/model releases.

## 11. Evaluation and observability

### Per-agent evaluation

- Task completion and schema validity.
- Evidence/source coverage.
- Factual correctness and citation precision.
- Tool-selection precision and permission compliance.
- Calculation agreement with deterministic services.
- Stale-data detection and abstention quality.
- Contradiction detection.
- Latency, token use, tool calls and cost.
- Robustness to prompt injection and untrusted documents.
- Privacy-scope isolation.

### System-level evaluation

- Correct agent routing and unnecessary-agent rate.
- Parallel workflow completion and critical-path latency.
- Evidence completeness at synthesis.
- End-to-end answer correctness.
- User usefulness feedback, not trading frequency.
- Failure recovery and graceful partial results.
- Cross-user leakage: zero tolerance.

Maintain frozen benchmark sets, holdout tasks and time-separated market periods. Do not tune and report performance on the same evaluation set.

## 12. Failure handling and budgets

- Maximum agent depth and fan-out are configured centrally.
- Each task has a deadline, model-token budget, tool-call budget and cost budget.
- Retry transient tool failures only; do not endlessly retry reasoning failures.
- Use circuit breakers for unavailable vendors or model providers.
- Return partial results with missing evidence clearly labelled.
- The deterministic market/quant product remains usable when LLM services are unavailable.
- If the verifier fails, the response is withheld or downgraded to a clearly labelled partial result.
- Every task has cancellation and timeout semantics.
- No agent can create an unbounded subagent tree.

## 13. Delivery roadmap

### Stage A — Harness foundation

- Define common task, evidence and trace schemas.
- Build Go orchestrator and agent registry.
- Implement two or three workers first: Data, Quant and Verification.
- Add typed tool registry and Rust quant gateway.
- Build deterministic replay and evaluation fixtures.

**Exit gate:** Tasks can be delegated, traced, validated and replayed with bounded cost and permissions.

### Stage B — Seven-worker pilot

- Add combined Macro/Equity worker.
- Add combined Market/Derivatives worker.
- Add Personalisation worker with strict private scopes.
- Add Synthesis stage to Verification worker.
- Integrate with the private copilot.

**Exit gate:** Representative user workflows produce evidence-linked answers, respect entitlements and pass cross-user isolation tests.

### Stage C — Ten-worker specialisation

- Split Macro and Equity/Sector roles.
- Split Market and Derivatives roles.
- Split Verification and Synthesis.
- Activate Sentiment/Regime worker.
- Measure whether specialisation improves quality enough to justify cost.

**Exit gate:** Specialist split improves benchmark performance or operational ownership without unacceptable latency/cost.

### Stage D — JEPA research worker

- Build point-in-time dataset and feature lineage.
- Benchmark JEPA against HMM/PCA and simpler baselines.
- Test Rust-native training/inference feasibility.
- Keep it offline until independently validated.

**Exit gate:** Measurable out-of-sample improvement, acceptable runtime/cost and approved model governance.

### Stage E — Harness Optimisation worker

- Collect redacted traces and failure categories.
- Build fixed task-level and system-level benchmark suites.
- Implement Propose–Probe–Compose candidate evaluation.
- Add approval, versioning and rollback.

**Exit gate:** Candidate harness improvements consistently pass safety and quality regression gates. No automatic production mutation.

## 14. Build-versus-buy and cost discipline

- Do not deploy a separate LLM for every agent by default.
- Use one or a small number of approved models with role-specific instructions and tool scopes.
- Route deterministic tasks to Rust/Go functions rather than LLM reasoning.
- Cache reusable public/licensed evidence within licence and freshness rules.
- Use smaller/cheaper models for classification and routing only after evaluation.
- Apply context limits, token budgets, deadlines and per-user quotas.
- Measure cost per completed workflow and per active user.
- Do not introduce a dedicated vector database, event bus or agent framework without measured need.

## 15. Acceptance criteria for production agent workflows

A workflow is ready only when:

1. Every task has authenticated scope and trace ID.
2. All tools are allowlisted and entitlement checked.
3. Outputs conform to versioned schemas.
4. Evidence includes source and timestamp provenance.
5. Deterministic calculations are independently reproducible.
6. The verifier can block unsupported claims.
7. Private user context cannot cross user/tenant boundaries.
8. Time, token, tool and cost budgets are enforced.
9. Failures produce safe partial results or abstention.
10. Harness/model versions are traceable and rollbackable.
11. Production instructions and policies cannot self-modify.
12. Regulatory and data-rights gates are satisfied for the actual feature.

## 16. Open decisions

1. Which LLM provider(s) and data-processing terms are acceptable?
2. Should the first pilot use a single Go process with logical workers or separate worker processes?
3. What initial task/token/cost budgets are acceptable?
4. Which benchmark questions and golden evidence packets define success?
5. Which agent roles require human research review at launch?
6. What is the exact data retention period for traces and evaluation artifacts?
7. Which agent workflows are permitted before RA/IA regulatory review?

---

## Final design principle

Build a controlled specialist workforce, not a swarm. The orchestrator routes work; agents produce scoped evidence; Go enforces identity, policy and workflow; Rust computes deterministic analytics; the verifier challenges claims; and the harness optimiser improves the system only through measured, approved releases.
