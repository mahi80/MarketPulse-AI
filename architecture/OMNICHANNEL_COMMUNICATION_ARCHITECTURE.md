# Omnichannel Communication and Notification Architecture

> Status: Proposed engineering design; provider, consent, template and legal requirements must be verified before launch.
> Channels: In-app, mobile push, email, SMS, WhatsApp Business Platform and Telegram Bot.
> Stack: Go notification control plane and workers; replaceable provider adapters.

## 1. Objective

Deliver relevant MarketPulse alerts, research briefs, account notices and workflow updates through channels explicitly selected by each user. The application remains the canonical location for full evidence, data freshness, disclosures and alert history. One central policy controls all channels to prevent duplicates, excessive frequency and consent violations.

## 2. Channels and intended use

| Channel | Use | Constraints |
|---|---|---|
| In-app inbox | Full alert history and evidence | Authenticated application |
| Push | Timely watchlist and workflow alerts | Device permission; minimal lock-screen detail |
| Email | Digests, research and account notices | Verified address, unsubscribe and preferences |
| SMS | Short high-priority or user-requested alerts | Cost and applicable Indian DLT/template/consent requirements |
| WhatsApp | Opted-in summaries, alerts and support | Official WhatsApp Business Platform/BSP; opt-in and approved templates where required |
| Telegram | Bot alerts, digests and links | User starts/links bot; secure account binding and platform limits |

Use official provider APIs or authorised aggregators. Do not automate personal WhatsApp accounts or use unofficial bulk-sending libraries.

## 3. Notification categories

- Market event and index/sector context.
- User-configured watchlist thresholds.
- Research, company filing and macro-release updates.
- Experiment/backtest completion and paper-trade events.
- User-authorised portfolio/journal reconciliation.
- User-defined risk/context alerts.
- Account/security, subscription/billing and service-status notices.
- Education and onboarding.

Promotional messages must be separately classified from service/transactional messages and follow applicable consent and messaging rules.

## 4. Per-user preference centre

Store explicit, editable settings for:
- Verified channel endpoints and link state.
- Consent by channel, category and purpose, with timestamp and withdrawal.
- Categories enabled per channel and minimum severity.
- Instant, batched, daily or weekly delivery cadence.
- Quiet hours and user timezone.
- Maximum frequency, cooldowns and per-user quotas.
- Language, message detail and accessibility preferences.
- Pause-all, per-watchlist mute, channel unlink and unsubscribe.
- Delivery failure, bounce and suppression status.

Persona can adapt language and explanation depth, not silently increase alert frequency or override quiet hours. Do not infer preferences from clicks, trading frequency or engagement.

## 5. Architecture

```mermaid
flowchart TD
  SRC[Market / Research / User / Account Events] --> API[Go Notification API]
  API --> POLICY[Consent / Entitlement / Preference Gate]
  POLICY --> CLASS[Classify / Deduplicate / Rate Limit]
  CLASS --> SCHED[Quiet Hours / Scheduler / Digest]
  SCHED --> Q[Durable Outbox and Queue]
  Q --> ROUTER[Go Channel Router]
  ROUTER --> APP[In-App Inbox]
  ROUTER --> PUSH[Push Adapter]
  ROUTER --> EMAIL[Email Adapter]
  ROUTER --> SMS[SMS Adapter]
  ROUTER --> WA[WhatsApp Adapter]
  ROUTER --> TG[Telegram Adapter]
  APP --> STATUS[Delivery Status / Audit]
  PUSH --> STATUS
  EMAIL --> STATUS
  SMS --> STATUS
  WA --> STATUS
  TG --> STATUS
  STATUS --> HOOK[Verified Provider Webhooks / Observability]
```

### Go components

- Notification API: accepts typed internal events and authenticated user actions.
- Policy service: checks consent, category, entitlement, linked endpoint, frequency and quiet hours.
- Template service: versioned, localised and channel-specific rendering.
- Scheduler/digest worker: batches low-priority items in user timezone.
- Durable outbox: begin with PostgreSQL transactional outbox and worker polling; introduce NATS/another broker only when measured needs justify it.
- Provider adapters: independent interfaces for push, email, SMS, WhatsApp and Telegram.
- Webhook receiver: verifies signatures/secrets and processes receipts idempotently.
- In-app inbox: canonical notification record and authenticated deep link.

Agents only create typed notification intents. They never call provider APIs directly; the notification service makes the final policy and delivery decision.

## 6. Data model and event contract

Logical entities:
- `notification_preferences`, `notification_channels`, `notification_consents`
- `notification_templates`, `template_versions`
- `notification_events`, `notification_deliveries`, `notification_delivery_attempts`
- `notification_digests`, `notification_suppressions`
- `provider_webhook_events`, `device_tokens`
- `telegram_account_links`, `whatsapp_contact_links`
- `sms_sender_and_template_registry`

Each event records event_id/schema_version/type, server-derived user/tenant scope, category/severity/expiry, source/evidence reference, source timestamp and freshness, approved content reference, deep link, idempotency key and policy metadata. Keep sensitive financial details out of queue payloads when protected artifact references suffice.

## 7. Provider-specific controls

**WhatsApp**
- Use official WhatsApp Business Platform or an authorised BSP.
- Capture required opt-in and purpose.
- Use approved templates for business-initiated messages where current rules require them.
- Respect service windows, template categories, opt-outs, quality limits and current Meta policies.
- Keep provider abstraction replaceable.

**Telegram**
- User must initiate or explicitly link the bot; do not cold-message arbitrary users.
- Bind Telegram identity using short-lived, single-use linking tokens; username alone is not proof.
- Verify webhook secret/token, deduplicate updates and offer unlink/mute controls.

**SMS in India**
- Use a provider/telemarketer route compliant with applicable TRAI/DLT requirements.
- Confirm principal-entity, header, content-template and consent setup for the actual message types.
- Separate promotional from service/transactional traffic as legally classified.
- A generic SMS gateway account must not be assumed sufficient.

**Email**
- Configure SPF, DKIM and DMARC.
- Process bounce, complaint and unsubscribe events.
- Separate marketing and transactional streams where appropriate.

**Push**
- Use platform push services such as FCM/APNs through an adapter.
- Secure device tokens and remove invalid tokens.
- Avoid detailed holdings or sensitive financial data in lock-screen text by default.

## 8. Financial-content and safety controls

- Include timestamp, market session and freshness in relevant market alerts.
- Distinguish user-configured threshold, observed fact, model interpretation and hypothetical scenario.
- Never frame an indicator trigger as a guaranteed prediction.
- Do not send personalised buy/sell/hold, target, stop-loss, allocation or mutual-fund scheme recommendations unless the relevant regulated service and suitability controls are authorised and active.
- Persona is not formal risk suitability.
- Link to authenticated evidence with source, assumptions, limitations and disclosures.
- Suppress or clearly label alerts dependent on stale/unavailable data.
- Keep SMS and lock-screen content minimal.

## 9. Security and privacy

- Verify phone/email before enabling a channel.
- Link WhatsApp/Telegram with single-use challenges.
- Encrypt endpoints and provider credentials; use managed secret storage.
- Verify provider webhook signatures/secrets and prevent replay.
- Apply per-user/channel/global rate limits and event deduplication.
- Protect against forged inbound commands and account enumeration.
- Inbound messages cannot authorise trades, disclose private portfolio data, change risk profiles or alter account security. Sensitive actions require authenticated app session and step-up verification.
- Audit consent, link/unlink, template version, dispatch and provider status.
- Define retention/deletion for messages, endpoints, webhook payloads and delivery logs.
- Test cross-user endpoint leakage and webhook forgery.

## 10. Reliability and cost

- Transactional outbox prevents loss between business commit and queue publication.
- Assume at-least-once delivery; use idempotency/deduplication rather than promising exactly-once delivery.
- Retry transient failures with bounded exponential backoff and jitter.
- Do not retry permanent failures such as invalid endpoints or withdrawn consent.
- Use dead-letter handling and audited operator replay.
- Respect provider rate limits and circuit breakers.
- Measure cost per delivered message and per active user; apply quotas and batch low-priority events.
- Provider outages must not affect ingestion or deterministic analytics.

## 11. Proposed APIs

| Method | Endpoint | Purpose |
|---|---|---|
| GET | `/api/v1/notifications` | User inbox |
| GET/PUT | `/api/v1/notifications/preferences` | Read/update preferences |
| POST | `/api/v1/notifications/channels/{channel}/link` | Start channel linking |
| POST | `/api/v1/notifications/channels/{channel}/verify` | Verify endpoint |
| DELETE | `/api/v1/notifications/channels/{channel}` | Unlink channel |
| POST | `/api/v1/notifications/{id}/read` | Mark read |
| POST | `/api/v1/webhooks/{provider}` | Verified provider callback |

These are proposed contracts, not implemented endpoints.

## 12. Rollout

### P0 — In-app and email
- Event schema, outbox, inbox, preferences, verified transactional email.
- Consent, unsubscribe, audit, retries and delivery status.
- Quiet hours and category preferences.

### P1 — Push and SMS
- Device registration and push.
- SMS provider selection and Indian DLT/template/consent review.
- Quotas, cost tracking and provider failure handling.

### P2 — WhatsApp and Telegram
- Official WhatsApp Business Platform/BSP, opt-in and template management.
- Telegram bot linking, secure webhook and unlink.
- Per-channel preferences and delivery receipts.

### P3 — Intelligent orchestration
- Persona-aware explanation depth, not risk inference.
- User-selected digests, event grouping, relevance ranking and adaptive throttling.
- Measure usefulness, opt-outs, complaints, delivery cost and latency.

## 13. Acceptance criteria

- Users can link, verify, pause and unlink channels.
- Consent is stored by user, channel and purpose.
- No message is sent before required consent and endpoint verification.
- Quiet hours, frequency caps, deduplication and entitlements are enforced.
- Every message traces to source event and template version.
- Webhooks are authenticated and idempotently processed.
- Opt-outs suppress applicable future messages.
- Sensitive account details are not exposed by default in SMS/lock-screen content.
- Delivery failure is observable and does not break analytics.
- No agent bypasses notification policy or sends directly.
- Applicable Indian messaging and provider rules are reviewed before enabling each channel.

## 14. Open decisions

1. WhatsApp BSP/provider shortlist.
2. Indian SMS/DLT provider and required registration/setup.
3. Email and push providers.
4. Whether Telegram is included in first pilot or later.
5. Default digest cadence and quiet-hours experience.
6. Default notification categories after consent.
7. Monthly budget and per-user caps.

## Final principle

One central notification policy, one preference centre, one auditable event history and multiple replaceable delivery adapters. Users choose where MarketPulse reaches them; the platform controls what is sent, why, when and under which consent.
