# MarketPulse AI — Financial-Market Intelligence & AGI Research

> **Mission:** Research and develop increasingly general learning, reasoning and world-modelling systems grounded in financial markets, while progressively training and owning our foundational models.
>
> **Research domain:** Financial markets, initially India — NSE equities, Nifty and Bank Nifty derivatives.
>
> **Long-term ambition:** A financial-market cognitive system that can perceive changing market conditions, form and test hypotheses, reason under uncertainty, learn from outcomes and transfer capabilities across instruments, regimes and tasks.
>
> **Status:** Research programme definition and early experimental foundation. No claim of achieved AGI.
>
> **Repository principle:** Research evidence determines architecture and priorities. Commercial work funds research; it does not redefine the mission.

## 1. The mission and boundary

MarketPulse AI is an AGI-oriented financial-market research laboratory. We are not primarily building a stock screener, trading bot, tips channel, generic chatbot or conventional analytics SaaS.

Financial markets are our initial experimental environment because they combine:
- Non-stationary dynamics and changing regimes.
- Multiple interacting time scales, from macroeconomic cycles to market microstructure.
- Heterogeneous evidence: prices, volume, order flow, derivatives, fundamentals, news and macroeconomic releases.
- Partial observability, uncertainty, delayed outcomes and feedback.
- A demanding need for causal reasoning, risk awareness and adaptation.

Our research objective is to develop systems that move beyond fixed indicators and task-specific rules toward reusable representations, predictive world models, reasoning, memory, continual learning and planning.

**Scientific discipline:** AGI is not a settled technical definition or a single benchmark. We will operationalise and measure specific capabilities, report limitations and avoid claiming AGI based on demos or narrow market performance.

## 2. Two coupled research tracks

### Track A — Financial cognitive system

Build an integrated system that can:
1. **Perceive:** ingest and reconcile market, macro, company, derivatives and textual evidence.
2. **Represent:** construct reusable representations of market state across instruments and time horizons.
3. **Model:** learn how market states evolve and how events or actions may change outcomes.
4. **Reason:** generate hypotheses, compare explanations, investigate causal claims and express uncertainty.
5. **Remember:** retain episodic, semantic and procedural knowledge, including prior hypotheses and their outcomes.
6. **Learn:** acquire new tasks and adapt to regime changes while measuring forgetting and transfer.
7. **Plan:** design experiments and evaluate strategies in controlled simulations, subject to explicit risk and approval boundaries.
8. **Verify:** check provenance, calculations, counter-evidence, calibration and reproducibility.

Existing foundation models may be used as replaceable scaffolding for language and perception. They are not the destination or proof that our system has general intelligence.

### Track B — Our own foundational models

Progressively research, train and own models for:
- General and multimodal representation learning.
- Market-state and action-conditioned world modelling.
- Temporal, compositional and causal reasoning.
- Memory formation, retrieval and consolidation.
- Continual learning and transfer across instruments, tasks and regimes.
- Multimodal understanding of structured data, text, images and eventually video/audio where useful.
- Integrated cognitive capabilities.

These are research directions, not a requirement to train many separate models. Begin with small, falsifiable experiments; merge or discard components based on evidence.

## 3. Core research programmes

| Programme | Central research question | Initial experiments |
|---|---|---|
| R1. Market representation learning | Can models learn reusable latent representations of market state? | JEPA-style prediction, masked/contrastive baselines, cross-instrument transfer |
| R2. Market world models | Can a model predict state transitions and consequences under changing conditions? | Latent dynamics, action/event conditioning, counterfactual simulation |
| R3. Regime intelligence | Can systems detect and adapt to changing market regimes without relying only on fixed labels? | HMM and statistical baselines, change-point detection, latent clustering |
| R4. Financial reasoning | Can a system construct, compare and falsify explanations for market behaviour? | Hypothesis generation, evidence retrieval, causal graphs, counter-evidence |
| R5. Persistent memory | Can the system retain useful market knowledge and update it when evidence changes? | Episodic/semantic memory, temporal retrieval, contradiction resolution |
| R6. Continual and transfer learning | Can new experience improve capability across instruments and regimes without catastrophic forgetting? | Replay, regularisation, modular adaptation, transfer tests |
| R7. Quant research agency | Can the system design and evaluate reproducible experiments rather than merely emit trading suggestions? | Strategy specification, backtesting, paper-trade review, experiment planning |
| R8. Metacognition and verification | Can it estimate uncertainty, detect errors and recognise capability gaps? | Calibration, abstention, critic models, independent verification |

### JEPA and world-model principles

JEPA is one candidate approach for learning predictive latent representations; it is not a complete AGI architecture or a trading signal. Compare it with simpler and competing approaches, including statistical models, autoregressive prediction, masked prediction and contrastive learning.

Every claimed improvement must be tested on downstream tasks and held-out periods. Latent deviations must not be labelled as sentiment, causality or probability of profit without separate validation.

## 4. Initial market scope

Start narrow enough to establish data quality and scientific control:
- NSE cash equities and major indices.
- Nifty and Bank Nifty derivatives.
- Daily and intraday time scales as permitted by data rights and compute.
- Macro and policy releases relevant to Indian markets.
- Sector/company fundamentals and corporate events where licensed.
- Options-chain, open-interest, implied-volatility and volatility-surface information where available and licensed.

Expand to other exchanges, asset classes or global markets only after demonstrating robust transfer and data-rights feasibility.

## 5. Cognitive architecture — research hypothesis

The initial architecture is modular and replaceable:

1. **Perception and ingestion:** timestamped, validated, entitlement-aware inputs.
2. **Representation layer:** shared latent representations across market modalities and time scales.
3. **World model:** predictive state representations and event/action-conditioned dynamics.
4. **Reasoning:** neural, statistical, causal and symbolic methods as experiments require.
5. **Memory:** working, episodic, semantic and procedural stores with temporal provenance.
6. **Learning:** offline training, continual-learning experiments and controlled adaptation.
7. **Executive/planning:** goal decomposition, experiment design and constrained action selection.
8. **Verification and governance:** deterministic calculations, provenance checks, uncertainty, policy and audit controls.

The system should distinguish observed facts, model estimates, hypotheses and decisions. LLM-generated text must never be treated as authoritative market data or a verified calculation.

## 6. Research evaluation and evidence standards

No capability is accepted because a demonstration looks impressive. Every experiment records:
- Falsifiable hypothesis and preregistered success criteria.
- Dataset provenance, licence, timestamp and version.
- Point-in-time correctness and corporate-action handling.
- Model/code version, configuration, seed and compute consumed.
- Baselines, ablations and independent held-out evaluation.
- Walk-forward and out-of-distribution tests.
- Leakage, survivorship and look-ahead-bias checks.
- Calibration, uncertainty and abstention behaviour.
- Reproducibility artifacts and failure analysis.

### Capability scorecard

| Capability | Evidence to collect |
|---|---|
| Representation | Transfer to held-out instruments, periods and tasks |
| Prediction/world modelling | State-transition quality, calibration and intervention tests |
| Regime adaptation | Detection delay, false alarms and performance under regime shifts |
| Reasoning | Evidence-grounded explanations, counter-evidence and falsification quality |
| Memory | Delayed retrieval, temporal consistency and contradiction updates |
| Continual learning | New-task learning, old-task retention and transfer |
| Planning | Long-horizon experiment completion, constraint adherence and recovery |
| Metacognition | Confidence calibration, error detection and appropriate abstention |

Use public benchmarks where relevant, but do not treat any single benchmark as a measure of AGI. Maintain private, versioned financial-market tests and guard against benchmark contamination. Financial backtests must include realistic fees, slippage, liquidity and point-in-time data; simulated performance is not live performance.

## 7. First 90-day research programme

### Days 1–30 — Establish the scientific baseline
- Finalise an operational definition and capability taxonomy.
- Review prior work in JEPA, world models, continual learning, causal reasoning and financial ML.
- Audit available datasets, permissions, quality and point-in-time limitations.
- Build experiment tracking, dataset versioning and evaluation harness.
- Benchmark statistical and open-model baselines on selected market tasks.
- Specify the first small representation-learning experiment.

**Exit gate:** reproducible baselines, documented data rights and a benchmark suite with held-out periods.

### Days 31–60 — Run original model experiments
- Train a small JEPA-style market representation model.
- Compare it with autoregressive, masked-prediction and statistical baselines.
- Prototype market memory and temporal retrieval.
- Test cross-instrument and cross-regime transfer.
- Measure leakage, calibration and failure modes.

**Exit gate:** at least one original experiment with independently measured results; negative results are acceptable and informative.

### Days 61–90 — Integrate a narrow cognitive prototype
- Connect market perception, representation, memory and a reasoning component.
- Introduce a controlled simulated research environment.
- Let the system formulate and test a market hypothesis under explicit constraints.
- Measure performance before and after learning.
- Publish an internal technical report, artifacts and next-stage decision.

**Exit gate:** a reproducible prototype and evidence of a specific capability improvement—not a claim of AGI.

## 8. Twenty-four-month research horizons

| Period | Primary focus | Decision gate |
|---|---|---|
| Months 0–3 | Baselines, data rights, evaluation and prototype | Reproducible scientific foundation |
| Months 4–6 | Original representations, world-model and memory experiments | Measurable advantage over baselines |
| Months 7–12 | Continual learning, transfer and cognitive integration | Evidence of adaptation across tasks/regimes |
| Months 13–18 | Small proprietary financial foundation model and multimodal research | Our model contributes a distinct, measured capability |
| Months 19–24 | Broader generalisation, long-horizon planning and independent evaluation | Robust evidence across multiple unseen market tasks |

This is an ambitious research schedule, not a promise that AGI will be achieved within 24 months.

## 9. Commercial strategy — finance the research, preserve the mission

Commercialisation is limited to financial-market intelligence and related research infrastructure. Revenue should create a sustainable funding loop for compute, data, researchers and model development.

Potential revenue streams, subject to data rights and regulatory review:
1. **Financial intelligence subscriptions:** market context, regime analysis, research workspaces and evidence-linked explanations.
2. **Quant research platform:** reproducible experiments, backtesting, scenario analysis and research workflows.
3. **Derivatives intelligence:** options, volatility and positioning analytics.
4. **Professional APIs:** validated market features, model outputs and research infrastructure.
5. **Institutional licensing:** private deployments and research tools.
6. **Research partnerships:** sponsored financial-market modelling and joint research.

The commercial product is not the mission. Avoid becoming a generic IT services company or allowing customer feature requests to consume the research programme.

Track revenue, gross margin after data/compute/delivery, retention, data cost per active user, research spend and customer concentration. Do not treat illustrative prices or revenue scenarios as validated forecasts.

## 10. Data, regulatory and market-integrity boundaries

- Obtain written rights for commercial use, display, storage, derived analytics, model training and redistribution. These permissions are distinct and must be checked separately.
- Broker API access does not automatically grant exchange-data redistribution or model-training rights.
- Preserve source, event time, publication time, retrieval time, revision status and licence metadata.
- Prevent look-ahead, survivorship and leakage in training and evaluation.
- Keep client/private data isolated; never use it for shared-model training without separate explicit permission and appropriate contractual safeguards.
- Obtain specialist Indian securities-law advice on actual functionality, compensation and delivery. SEBI Research Analyst and Investment Adviser requirements may apply depending on the service.
- Do not distribute personalised security-specific recommendations or regulated research before applicable authorisation and controls are in place.
- No autonomous order execution in early research stages. Any later execution research requires separate legal, risk, security and human-approval gates.
- No guaranteed-return claims or presentation of backtests as actual client performance.

## 11. Technology strategy

Separate experimental training from production serving and cognitive orchestration.

| Layer | Direction |
|---|---|
| Research/training | Python and PyTorch initially for ecosystem maturity |
| High-performance compute/runtime | Rust where benchmarks justify it |
| APIs/orchestration | Go |
| Data | PostgreSQL, object storage and versioned Parquet datasets |
| Experiment tracking | MLflow or equivalent |
| Dataset/model versioning | DVC or equivalent, plus immutable artifact metadata |
| Inference | Evaluate ONNX Runtime and suitable native runtimes per model |
| Compute | Existing local GPU for small experiments; rented accelerators only when justified |
| Deployment | Simple reproducible environments before distributed infrastructure |

The existing RTX 4080 Laptop GPU with approximately 12 GB VRAM is suitable for small experiments and inference, not frontier-scale pretraining. Do not buy large compute capacity until experiments establish a need.

Rust remains important for performance-sensitive services and runtime, but research should not be blocked by a language constraint. Compare Rust-native training tools with established research frameworks and document trade-offs.

## 12. Research governance and operating principles

1. No AGI claims without broad, independently evaluated evidence.
2. No demo-driven acceptance; preserve baselines and failed experiments.
3. No benchmark gaming or leakage; maintain private held-out tests.
4. No uncontrolled online weight updates or self-modification.
5. Model changes require versioning, evaluation, approval and rollback.
6. Deterministic services own financial calculations; language models cannot invent values.
7. Separate research hypotheses from deployed capabilities.
8. Protect user, customer and vendor data with strict access controls.
9. Record compute, data and researcher time to understand scientific efficiency.
10. Prefer the simplest model that demonstrates the capability; complexity must earn its place.

## 13. Initial team and capital discipline

Prioritise a small research team:
- Founder/research architect: mission, architecture and research prioritisation.
- Foundation-model/representation researcher.
- World-model or continual-learning researcher.
- Research engineer: datasets, training, evaluation and reproducibility.
- Quantitative finance specialist: market methodology, point-in-time correctness and validation.
- External legal/compliance support for Indian financial-market services.

Use collaborators and academic partnerships where possible. Do not hire a large team before the research hypotheses and funding are clear.

The previously discussed ₹8 lakh envelope is only seed-stage planning capital. It can support baselines, small experiments, data evaluation and a prototype; it cannot fund frontier-scale foundation-model training. Release spending in stages and preserve runway.

## 14. Repository map

- `research/` — charter, operational definition, literature review, hypotheses and roadmap.
- `cognitive-architecture/` — perception, reasoning, memory, planning and orchestration.
- `foundation-models/` — representation learning, world models, reasoning, multimodal and continual learning.
- `experiments/` — baselines, training runs, ablations and experiment registry.
- `benchmarks/` — reasoning, generalisation, transfer, planning and market-specific evaluation.
- `infrastructure/` — training, inference, datasets and evaluation.
- `safety/` — autonomy boundaries, model evaluation and release controls.
- `publications/` — technical reports and reproducible research outputs.

Existing market research, financial product, suitability, agentic and technical architecture documents remain useful supporting material. They should be treated as legacy or supporting plans and progressively reconciled with this research mission, not as the controlling product strategy.

## 15. Guiding principle

**Build intelligence, not a collection of financial tools. Use financial markets as the first demanding environment in which that intelligence must learn, reason, adapt and prove itself. Earn revenue from validated financial capabilities, and reinvest it into original research.**

---

*This is a research strategy, not a claim of achieved AGI, investment advice or legal advice. Financial-market deployment requires current data-rights, security and regulatory review.*
