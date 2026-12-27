# Investor Persona, Risk Profiling and Suitability Architecture

> **Status:** Product and control architecture; must be reviewed by qualified Indian securities counsel before any personalised investment-advice feature is activated.
> **Scope:** Indian investors, mutual funds and listed securities initially.
> **Critical distinction:** Product personas support UX and education. A regulatory client risk profile and suitability assessment is a separate, explicit, auditable process. An AI agent must not infer or certify either.

## 1. Product objective

MarketPulse should adapt its explanations and research workflows to a user's stated experience, goals, time horizon, product knowledge and preferences. Where the business is legally authorised to provide investment advice, a separate suitability process must assess whether a specific investment/product is appropriate for that client.

The platform must not equate "aggressive investor" with "suitable for any high-risk product", nor treat a questionnaire score as permission to recommend a product.

## 2. Separate three concepts

### A. Product persona

Used for onboarding, interface complexity, education and feature discovery. Examples:

- New investor / learning.
- Long-term wealth builder.
- Goal-based mutual-fund investor.
- Active equity researcher.
- Derivatives learner / experienced derivatives user.
- Quantitative strategy researcher.
- Income and capital-preservation focused user.

Personas can overlap and can change. They are not risk classifications and must not determine suitability.

### B. User-stated investment preferences

Examples:

- Preferred instruments: mutual funds, equity, ETFs, debt funds, listed securities.
- Investment horizon and liquidity needs.
- Goals selected by the user.
- Preferred explanation language and level of detail.
- Self-declared experience and product familiarity.
- Preference for volatility, drawdown explanations and education.
- User-selected watchlists and research interests.

These preferences personalise content but do not prove capacity to bear loss.

### C. Formal risk profile and suitability assessment

Where investment advice is being provided, use a documented, counsel-reviewed process consistent with applicable SEBI IA requirements. It should capture, where relevant and lawfully required:

- Age and relevant life-stage context.
- Investment objectives, purpose and time horizon.
- Income and stability of income.
- Existing investments and assets.
- Liabilities, borrowing and financial commitments.
- Risk appetite / willingness to accept loss.
- Risk capacity / financial ability to absorb loss.
- Investment knowledge and experience.
- Liquidity needs and emergency-reserve considerations where relevant to the advice.
- Product-specific understanding and ability to bear the product's risks.

Collect only necessary information, explain why it is requested, obtain appropriate consent and protect it as sensitive financial context.

## 3. Risk dimensions — do not collapse into one label

Keep separate dimensions and evidence:

1. **Risk willingness:** how much volatility/loss the user says they can emotionally tolerate.
2. **Risk capacity:** how much financial loss the user's circumstances can withstand without jeopardising essential goals or obligations.
3. **Risk need:** whether the user's stated goal/time horizon plausibly requires taking investment risk; this does not justify exceeding capacity.
4. **Knowledge and experience:** familiarity with the specific product and its risks.
5. **Liquidity/time horizon:** when money may be needed and whether the product can reasonably be held.
6. **Concentration/exposure:** existing asset allocation and correlated exposures, if supplied and consented.

A conservative willingness combined with low capacity should not be overwritten by an aggressive answer to one questionnaire question. Where dimensions conflict or data is missing, flag for clarification or human review rather than forcing a confident label.

## 4. Illustrative persona bands

These are product UX labels only, not SEBI-prescribed categories or automatic recommendations.

| UX label | Typical user-stated preference | Product experience |
|---|---|---|
| Capital preservation focused | Prioritises stability and liquidity | Explain capital risk, credit risk, duration and liquidity; avoid implying capital guarantee |
| Cautious / conservative | Low tolerance for volatility | Show downside scenarios and product risk prominently |
| Balanced | Accepts some volatility for growth | Explain asset mix, horizon, drawdown and diversification |
| Growth oriented | Accepts higher volatility for long-term goals | Show concentration, valuation, drawdown and scenario risk |
| High-risk / experienced | Self-reports high volatility tolerance and relevant knowledge | Provide advanced research and stress analysis; still assess loss capacity and suitability |
| Exploring / unknown | Insufficient or inconsistent information | Education mode; no personalised product recommendation |

Do not infer a user's risk band from age, wealth, job, chat history, trading frequency, location, device or behavioural engagement. Do not infer risk appetite from a user's willingness to take a quiz.

## 5. Mutual-fund research and suitability workflow

A future mutual-fund module may support education, comparison and (only when permitted) personalised advice.

### Product facts to evaluate

- Scheme category and mandate.
- Scheme Riskometer and benchmark Riskometer where applicable.
- Asset allocation and underlying exposures.
- Equity/debt/credit/duration/sector concentration.
- Volatility, drawdown and downside history with suitable caveats.
- Expense ratio and other relevant costs.
- Exit load, lock-in and liquidity restrictions.
- Portfolio turnover and concentration.
- Fund manager/process history, where relevant.
- Benchmark and peer comparisons, without cherry-picking.
- Tax treatment only with current, appropriately qualified information.
- Direct vs regular plan distinction and conflicts/compensation disclosures where relevant.
- Source date, factsheet period and data provenance.

### Suitability sequence

1. Determine whether the user's request is general education, non-personalised research or personalised advice.
2. Apply the current legal/product boundary configured by counsel.
3. If advice is not authorised, provide neutral education and factual comparison only; do not produce a personalised scheme selection or allocation instruction.
4. If the service is authorised and the user has completed the required onboarding, obtain and communicate the user's risk profile with required consent.
5. Assess the proposed scheme/product against objective, horizon, liquidity, risk willingness, risk capacity, knowledge and existing exposure.
6. Record why the product is suitable, what alternatives were considered and what risks/limitations remain.
7. Escalate contradictions, missing information, complex products or edge cases to qualified human review.
8. Store the recommendation, inputs, product data version, suitability rationale, disclosures, approvals and user communication as an auditable record.
9. Refresh profile and suitability information periodically and when material circumstances change, following the applicable rules and policy.

A scheme's Riskometer is one product-risk input; it is not a substitute for client risk profiling or a suitability assessment.

## 6. AI and agent boundaries

- Personalisation Agent may retrieve consented preferences and a completed, approved profile to tailor explanation depth and relevance.
- A separate deterministic **Risk Profile & Suitability Service** owns questionnaire versions, scoring rules, profile status, suitability checks and audit records.
- The LLM may explain a completed assessment or summarise product facts, but cannot independently assign or upgrade a formal risk profile.
- The LLM cannot override a suitability failure, missing profile, expired profile, missing consent or regulatory block.
- The Orchestrator must check request classification before dispatching specialist agents.
- The Verification Agent checks that product facts, Riskometer, source date and suitability rationale are present where required.
- A deterministic policy gate blocks personalised advice unless the entity, service, client onboarding and workflow are authorised and complete.
- Human reviewer approval is required wherever the legal/control framework specifies it.

## 7. Questionnaire and profile governance

- Questions must be clear, fair, non-leading and understandable.
- Store questionnaire version, responses, scoring-rule version, timestamp and source of each field.
- Explain the resulting profile to the user and provide a way to correct inaccurate information.
- Obtain and retain the consent/acknowledgement required by the applicable framework.
- Record missing, stale, conflicting or user-declined answers.
- Reassess periodically and when relevant financial circumstances, goals or liabilities change.
- Test questionnaire tools for fitness, limitations, bias and inconsistent outcomes.
- Do not let an LLM change a user's answers or profile without explicit user action and the required review.

## 8. Data privacy and access control

Financial profile information is private user data.

- Collect only what is necessary for the service and legal obligations.
- Use explicit purpose notices and appropriate consent.
- Enforce user/tenant isolation in APIs, database row-level security and retrieval filters.
- Encrypt data in transit and at rest; minimise staff access.
- Do not send unnecessary financial details to model providers.
- Do not include identifiable financial profiles in shared agent memory or generic evaluation datasets.
- Define retention, correction, deletion, backup and legal-record obligations before launch.
- Keep a full audit trail of profile access, changes, suitability decisions and recommendations.

## 9. Regulatory and business-model gates

The exact boundary between general information, research, investment advice and distribution depends on the actual service, personalisation, compensation and delivery—not the product label.

Before activating any scheme-specific personalised mutual-fund recommendation or securities allocation:

- Obtain written Indian securities-law advice on the proposed user journey and revenue model.
- Determine whether the service requires SEBI IA registration, RA registration, AMFI registration/distribution arrangements or another applicable authorisation; do not assume one permission covers every activity.
- Review direct vs regular plan handling, commissions, conflicts, client-level segregation and disclosures.
- Verify current requirements for qualifications, agreements, fees, KYC, risk profiling, consent, suitability, records, grievances and audits.
- Keep advice, research, education and distribution journeys separately classified and logged.
- Never imply guaranteed returns or risk-free investments.

This document is an engineering/product design, not a legal conclusion. Obtain current professional advice before offering the feature.

## 10. Release plan

### P0 — Education and preference personalisation
- User-selected persona for interface and education only.
- Goal/horizon/preferences fields with clear purpose.
- Neutral mutual-fund concepts and scheme-fact explanations.
- No personalised scheme recommendation or allocation instruction.

### P1 — Research and comparison
- Licensed scheme facts and Riskometer data.
- Side-by-side factual comparison, costs, exposures and risk disclosures.
- Source dates, methodology and data freshness.
- Legal review of whether each feature remains general information/research.

### P2 — Regulated suitability capability
- Risk questionnaire and formal profile workflow.
- Risk Profile & Suitability Service.
- Product suitability rules, records and consent.
- Human review, agreements, disclosures, grievance and audit operations.
- Enable only after applicable registrations and controls are confirmed.

### P3 — Portfolio-aware personalisation
- User-authorised portfolio aggregation/import.
- Exposure, concentration and goal progress views.
- Refresh triggers and suitability re-assessment workflow.
- Strong consent, deletion and security controls.

## 11. Acceptance criteria

- Product persona is never mistaken for a formal risk profile.
- Risk willingness and capacity are stored and evaluated separately.
- Missing/conflicting information triggers abstention or review.
- User can inspect and correct their supplied profile.
- Scheme Riskometer is never treated as the complete suitability decision.
- Advice is blocked unless legal and profile prerequisites are satisfied.
- Every suitability result is reproducible from versioned inputs, rules and product data.
- Cross-user privacy tests pass.
- No model can bypass or rewrite the suitability engine or policy gate.
