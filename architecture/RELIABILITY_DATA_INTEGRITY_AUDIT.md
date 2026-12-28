# Reliability and Data-Integrity Audit

- **Baseline:** `main` at `78c64f1` ("Add DhanHQ and Angel One historical market-data adapters")
- **Date:** 2026-12-28
- **Scope:** focused reliability and data-integrity audit; no new product features. Paper-research only.
- **Method:** static review of the latest `main`, plus failure-injection and independently calculated tests added in this change. Full Go test and race suites were run locally; opt-in PostgreSQL integration tests were not run (no `TEST_DATABASE_URL` configured locally).

## Executive summary

The ingestion/dry-run/receipt path, backup archive handling and fill reconciliation had concrete defects that are fixed here and covered by regression tests. Two platform-level gaps remain open and are release blockers for onboarding mutually untrusted workspaces or running more than one writer:

1. **P0 - Cross-workspace isolation is absent for all file-backed market data, imports and research records.** Only Postgres accounts/memberships/sessions and assistant data are tenant/user-scoped. Bars, runs, journal, reviews, tradebooks, watchlists, instruments, ingestion receipts and the audit log are global; any authenticated account (including a read-only viewer) or any global API key can list/read/mutate/delete them across workspaces.
2. **P1 - Backup does not cover PostgreSQL accounts/assistant data**, is not a globally consistent snapshot under live writes, and archives are unsigned/unencrypted. `mp-backup` now handles the container default audit location and truncated archives correctly, but Postgres needs a separate tested `pg_dump`/restore procedure.
3. **P1 - Authentication/API-key lifecycle is minimal:** static global keys with no key IDs, expiry, rotation, revocation endpoint, per-key usage audit or workspace scoping; no login rate limiting/lockout or failed-auth audit; PBKDF2-HMAC-SHA256 at 120,000 iterations and minimum 8-byte passwords; no reset/change/MFA; API-key auth fails open outside production when unset.

## Findings overview

| ID | Severity | Area | Finding | Status |
| --- | --- | --- | --- | --- |
| F1 | P0 | Isolation | File-backed stores, imports, ingestion receipts and audit log are not tenant-scoped | **Partially fixed / P0 open for multi-workspace** - fail-closed single-tenant guard, tenant attribution; stores remain unscoped |
| F2 | P1 | Backup/recovery | Archives exclude PostgreSQL; live multi-file backup is not globally consistent; unencrypted/unsigned | **Partially fixed** - coordinated PostgreSQL dump/restore + optional encryption + concurrent-modification detection; global snapshot still requires quiescence |
| F3 | P1 | Auth | Static API keys lack lifecycle/revocation/per-key audit; no rate limiting/lockout; basic password policy | **Partially fixed** - managed API-key lifecycle, rate limits, PBKDF2 600k/lazy rehash, failed-auth audit; static keys still global/process-local limits |
| F4 | P1 | Ingestion | Process crash mid multi-symbol apply can leave partial bars/meta (no WAL/recovery); cross-process writes unguarded | **Fixed for ingestion** - durable journal + startup recovery + process termination tests; direct single-symbol import still has a narrow crash window |
| F5 | P1 | Audit | Audit append errors after committed mutations are ignored; audit logger is process-local | **Fixed for API mutations** - failures roll back/fail closed and readiness stays failed; audit file remains process-local/unrotated |
| F6 | P1 | Backup | `Verify`/`Restore` accepted archives truncated in the gzip trailer; audit log inside `DATA_DIR` archived twice | **Fixed** + tests |
| F7 | P1 | Ingestion/fills | Receipts/imports could be partially written; embedded `receipt_id`/`import_id` not validated; suffix sort was lexical (`-10` before `-2`) | **Fixed** + tests |
| F8 | P1 | Ingestion | Snapshot/apply/rollback raced direct bar imports; rollback failures hidden; bar CSV/meta writes not paired on metadata failure | **Fixed** + tests |
| F9 | P1 | Financial | Fill reconciliation silently dropped valid sub-epsilon quantities; charge allocation/partial flip lacked an independent hand fixture | **Fixed** + fixture |
| F10 | P2 | Deployment | Only one writer instance is safe (process-local mutexes, local disk, audit logger); no multi-instance/rolling-deploy support | **Partially fixed** - OS `.write.lock` rejects concurrent processes; still single replica only (no HA/fencing) |
| F11 | P2 | Integrity | Corrupt receipt/import list aborts whole list; receipts/imports lack content checksum/signature on reread | **Fixed (fail-closed)** - ID validation + structured corrupt listing errors; no signature/checksum envelope on reread |
| F12 | P2 | Financial | Rust engine P&L/cost/indicator/payoff formulas not independently recomputed in this pass | **Fixed** - independent Python-generated golden vectors |

---

## 1. Ingestion atomicity, dry-run parity and receipt integrity

### Fixed

- **Atomic, collision-safe receipts and imports.** New `internal/atomicfile/atomicfile.go` writes a temp file in the target directory, fsyncs it, then publishes it with an exclusive hard link (`os.Link`). `ingest.writeReceipt` and `fills` import persistence use it, so a reader never observes a partially written final file and concurrent identical deliveries retain suffix retry semantics (`services/api-go/internal/ingest/receipt.go`, `services/api-go/internal/fills/fills.go`).
- **Receipt ID consistency.** `writeReceipt` now assigns `report.receipt_id` before serializing, and `readReceipt` rejects an outer `receipt_id` that does not match the filename or a non-empty embedded `report.receipt_id` that differs (legacy receipts with an empty embedded ID remain readable). Tradebook imports similarly reject a non-empty `import_id` mismatch with the filename.
- **Chronological listing.** Receipt and tradebook import IDs use the timestamp + digest + numeric retry suffix. Listing now compares the suffix numerically (`base-11` newer than `base-10`), fixing lexical mis-ordering and avoiding temp-file leakage.
- **Serialized transactional ingestion.** `bars.Store.WithTransaction(func(tx *bars.Tx) error)` holds the store mutex for a whole operation. Ingest dry-run, snapshot, apply, rollback and receipt write run inside one transaction; `planSymbol`/`applySymbol` use `tx.Load`/`tx.Meta`/`tx.ImportCSVWithMeta`. Direct bar imports therefore cannot interleave between snapshot and apply, and dry-run plans against a stable snapshot.
- **Rollback failures surfaced.** Apply and receipt-write rollback failures are wrapped into the returned error while preserving `errors.Is` (`fmt.Errorf("%w (rollback also failed: %v)", err, rbErr)`). Direct bar imports snapshot CSV+metadata first and restore both if metadata persistence fails.
- **New regression tests:**
  - `TestDryRunApplyParityForUpdateAndInsert` - dry-run updates/inserts leave bars and receipts unchanged; apply counts, range, rows and receipt presence match dry-run; a second apply is idempotent.
  - `TestDryRunMatchesApplyOnCorruptMeta` (existing, retained), `TestConcurrentIdenticalDeliveriesKeepEveryReceipt`.
  - `TestReceiptRejectsEmbeddedIDMismatch`, `TestReceiptSuffixesSortNumerically` (11 receipts at a fixed clock: `-11` down to base, no non-`.json` temp leftovers).
  - `TestImportRejectsIDMismatch`, `TestImportSuffixesSortNumerically` (tradebooks).
  - `TestWithTransactionBlocksDirectImport` - a direct import blocks while a transaction is held, then completes against final state.

### Open residual risk

- **Crash atomicity (F4).** All-or-nothing validation and rollback cover request failures in-process, but there is no write-ahead log or startup recovery journal. A process kill, power loss or disk error during a multi-symbol apply can leave a subset of symbols updated and no receipt, or bars/meta partially inconsistent. Crash injection/kill -9 recovery is not covered.
- Process-local transaction only; two API processes writing the same `DATA_DIR` are unsupported (F10).
- Ingest audit append errors are ignored after a successful run (F5).
- One corrupt receipt/import file makes the whole listing return a store error (F11); stored receipts/imports carry no checksum/signature for reread integrity.

## 2. Cross-workspace isolation (P0 - open)

**Verified gap:** Postgres-backed accounts, memberships, sessions and assistant conversations/messages/feedback/memory are filtered by `tenant_id` (assistant additionally by `user_id`; cross-workspace access returns `404`). However, every legacy file-backed store is deployment-global and its API handlers do not take a tenant/workspace scope from the session: bars/market-data provenance, backtest runs, journal, reviews, tradebooks/fills imports, watchlists, instruments, ingestion receipts and the audit JSONL log. This matches the existing note in `services/README.md` (security section), now expanded to list imports/receipts/audit and the read exposure.

**Impact:** Any registered account in any workspace can list/read all stored research and market data; any `member`/`owner`/`admin` or global `write` API key can create/update/delete/import across workspaces. A `viewer` is blocked from mutations by middleware but can still read everything. Audit events expose other workspaces' actor emails, tenant IDs and actions to anyone able to read the audit file. Global API keys bypass workspace concepts entirely.

**Evidence:** No tenant/workspace field or filter exists in `internal/bars`, `internal/runs`, `internal/journal`, `internal/reviews`, `internal/watchlists`, `internal/instruments`, `internal/ingest`, `internal/fills`, or their handlers; only `internal/accounts` and `internal/assistant` carry tenant/user columns and scoped queries. Unit HTTP tests use fake stores to confirm assistant/account tenant arguments; opt-in Postgres integration tests (`TestIntegrationTenantsMembersAndRoles`, `TestIntegrationAssistantConversationsScopedByTenantAndUser`, etc.) were skipped here because `TEST_DATABASE_URL` is not configured.

**Remediation:** Either (a) enforce a documented single-tenant deployment until stores move to Postgres, or (b) tenant-scope every store (tenant ID in paths/rows and query filters), pass the session's active tenant into handlers, scope global API keys to one tenant (or explicitly admin-only), add cross-tenant 404/403 tests, and migrate existing data to an owner workspace. Do this before allowing mutually untrusted workspaces.

## 3. Authentication, authorization and API-key lifecycle (P1 - open)

**Implemented and verified:** API keys parse as `actor:read|write:secret`, require ≥ minimum secret length, store only SHA-256 hashes and compare in constant time; production startup fails closed without `API_KEYS`; read keys get `403` on mutations; `Authorization` takes precedence over `X-API-Key`; logs/audit/errors do not echo secrets. Sessions use random opaque tokens stored as SHA-256 hashes, `mp_session` is HttpOnly/SameSite=Lax/`Secure` in production, logout revokes, TTL is configurable. Viewer read-only guard is endpoint-allowlisted; public unauthenticated paths are only exact register/login; `/healthz`/`/readyz` are public. Account/assistant writes emit audit events with session email actor.

**Gaps:**
- Static global API keys: no key ID, expiry, rotation grace, revocation endpoint, last-used/usage audit, or per-workspace scope; any change requires restarting the process and affects all clients.
- No registration/login rate limiting, backoff, lockout or failed-login audit event; no brute-force/credential-stuffing controls at the app layer.
- Passwords: PBKDF2-HMAC-SHA256 at 120,000 iterations, minimum 8 bytes (max 256), no reset/change flow, email verification, breached-password check or MFA.
- `Secure` cookie and fail-closed startup depend on `APP_ENV` being exactly `production`; a non-production `APP_ENV` with no `API_KEYS` disables API-key auth by design (development behavior, misconfiguration risk).
- Authorization is coarse: roles gate account/assistant endpoints but cannot restrict legacy shared stores (F1); audit append failures are ignored (F5).

**Remediation:** Add hashed API-key records with key IDs, scopes, expiry/rotation/revocation and usage audit (ideally DB-backed); rate-limit and audit failed login/register/auth attempts; raise password KDF cost or adopt Argon2id and add reset/change + email verification as account features; enforce production config validation (refuse startup if env is not development/test and keys are missing); scope keys/roles to workspace resources.

## 4. Financial calculations and reconciliation fixtures

**Fixed:** `fills.RoundTrips` inner consumption loop now uses `qty > 0` instead of `qty > eps`, then snaps floating residue to zero after subtraction. Previously a valid trade of size ≤ `eps` (1e-9) was silently dropped from round trips and charge allocation.

**Independent fixture added:** `TestIndependentPartialFlipAndChargeFixture` hand-calculates a five-fill sequence (buy 10@100 fee 10, buy 5@110 fee 5, sell 7@120 fee 7, sell 10@118 fee 10, buy 5@112 fee 5):

| Round trip | Side/qty | Entry avg | Exit avg | Gross | Allocated charges | Net | Fills entry/exit |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 0 | long 15 | 103.33333333333333 | 118.93333333333334 | 234 | 30 | 204 | 2 / 2 |
| 1 | short 2 | 118 | 112 | 12 | 4 | 8 | 1 / 1 |
| Remainder | open long 3 | - | - | - | 3 unallocated | - | warning |

Totals asserted independently: input fill charges 37, allocated 34, open-position charges 3; reconciliation expected gross/costs/net 252/23/229 versus actual gross/allocated charges/net 246/34/212; gross diff −6, net diff −17, raw charge diff +14; expected/actual weighted average basis-points values; per-trade pair diffs; charge breakdown `Brokerage 15 / STT 5 / GST 3`. All assertions pass. A companion test confirms a `1e-12` buy/sell pair is retained with gross `1e-12` and charges `2e-12`.

**Open (F12):** This pass independently validates fill parsing/round-trip weighting/charge allocation/reconciliation arithmetic in Go. Rust `mp-engine` backtest trade P&L, cost model, indicators, payoff and walk-forward outputs were inspected only at the field/contract level, not independently recomputed against separate hand/vector fixtures. Reconciliation assumes expected trades pair in chronological order with actual round trips; when expected costs are absent/zero, cost/net diffs still report nonzero values with warnings. Add golden vectors generated outside the engine.

## 5. Backup restoration and recovery under failure

**Fixed and tested:**
- `Create` resolves and cleans `AUDIT_FILE`; if the audit file lies inside `DATA_DIR` (container default `/data/audit.jsonl`) it is archived once as `audit.jsonl` and skipped during the `DATA_DIR` walk (`TestCreateAuditInsideDataDirArchivedOnce` verifies paths and restore layout).
- `walkArchive` drains the gzip stream after tar EOF, rejecting non-zero trailing decompressed data and surfacing gzip CRC/size errors (`TestRestoreCleansStagingOnTruncatedArchive`: truncating the last 12 bytes now fails restore and leaves no destination/staging leftovers). Previously Go's gzip trailer was never verified and truncated archives could verify/restore.
- Existing behavior retained and tested: manifest-first archive, manifest count/total/path validation (no traversal/absolute/duplicates), per-file SHA-256, hash re-check while streaming (mid-backup modification fails), symlink rejection, atomic temp output, restore into sibling staging with rename only after full validation, cleanup on failure, refusal to overwrite existing destination.

**Open residual risk (F2):**
- No PostgreSQL dump/restore integration: accounts, sessions, memberships and assistant data are excluded from `mp-backup`; a restore leaves the service without matching users/assistant state unless `pg_dump` is taken and restored separately at the same recovery point.
- Not a globally consistent cross-store snapshot under live writes; quiesce the single writer or snapshot the volume. Some stores mutate several files (CSV+meta, snapshot+rollback) without crash/WAL guarantees.
- Archives are unencrypted and unsigned; per-file SHA-256 detects accidental corruption, not an attacker who rewrites archive and manifest. Audit log growth can fail backup; no automated retention/rotation.
- No scheduled backup/restore drill automation; CLI backup is manual. Restore refuses an existing destination, so in-place recovery needs a documented swap procedure.

## 6. Deployment assumptions (filesystem persistence and multiple instances)

**Verified:** Docker image runs as non-root uid/gid 10001 on 8080 with `APP_ENV=production`, `DATA_DIR=/data`, `AUDIT_FILE=/data/audit.jsonl`, `/data` volume mount, required `API_KEYS`, optional `DATABASE_URL` for accounts/assistant, `HEALTHCHECK` on `/healthz` and detailed `/readyz` probes. Container defaults are now reflected in backup dedupe and docs.

**Limits (F10):**
- All concurrency protection is process-local (`sync.Mutex` in bars/runs/journal/reviews/instruments/ingest/audit; ingest transaction and audit logger are per-process). There is no file locking or distributed lock. Two replicas against the same volume - including shared EFS - or rolling deploys with overlapping writers can race, overwrite or corrupt files; audit lines are only serialized within a process.
- File stores are local-disk single-writer; scaling out requires moving runs/research/imports to Postgres or adding a single-writer service/queue with fencing.
- Session/API-key configuration is per-process env; global static keys and workspace isolation gaps (F1) are deployment-level constraints. Container CI smoke covers SPA/auth/engine payoff only; no multi-replica or failure-recovery test exists.

**Remediation:** Keep exactly one replica and a ReadWriteOnce persistent volume; stop/snapshot before backup; document restore to a fresh volume + fresh destination and separate Postgres restore; if high availability is needed, first move mutable state to Postgres (or introduce a fenced single writer), then revisit multi-instance deployment.

---

## Verification performed

Run from `services/api-go` on WSL Ubuntu:

```bash
gofmt -l <touched files>   # no output
go vet ./...
go test ./...
go test -race ./...
```

All packages passed (`go test ./...` and `go test -race ./...`), including the new tests listed above. Pre-existing CRLF-tracked files outside this change were not reformatted or staged. PostgreSQL integration tests were skipped because `TEST_DATABASE_URL` was unavailable in this environment; Docker image rebuild and live multi-instance/Postgres restore were not exercised locally (CI covers the required container/end-to-end checks).

## Recommended order before further feature work

1. Decide the tenancy posture: single-tenant-only deployment guard or tenant-scope all file-backed stores, imports, receipts and audit access; add cross-workspace tests.
2. Add a tested PostgreSQL backup/restore runbook (consistent point with file archive) and perform a restore drill.
3. Add API-key lifecycle (IDs, expiry/rotation/revocation, usage audit, tenant scoping) and login/register rate limiting + failed-auth audit; raise password KDF cost.
4. Make audit appends durable/transactional or fail the operation with an explicit recovery path; add log rotation/monitoring.
5. Add crash-recovery (WAL/recovery journal or transactional DB) for multi-symbol ingestion and remove the single-writer assumption only with fencing.
6. Add independent golden-vector tests for Rust engine P&L/costs/indicators/payoff, and harden corrupt-file listing (skip/quarantine with error surface) plus stored checksums for receipts/imports.


---

# Remediation status (2026-12-29)

Branch `remediation/reliability-integrity-hardening` (base `main` `067eec1`; PR #22 squash-merged, PR #23 open and not merged). No merge of PR #23 was performed; all required suites were executed locally except where explicitly noted below.

## Post-review hardening (PR #23 review follow-up)

- **Audit failure cannot log the user in.** Registration and login persist the required success audit event before setting the session cookie; an append failure returns `500 audit_persist_failed` with no cookie and best-effort revokes the newly created session. Evidence: `TestLoginAuditFailureRevokesSessionAndSetsNoCookie`, `TestRegisterAuditFailureRevokesSessionAndSetsNoCookie`, `TestAuditPersistFailureIsReportedAndReadinessFails`.
- **Account lockout cannot deny a valid password.** The account-wide failed-attempt bucket no longer blocks before credential verification: correct credentials always succeed and clear both source/account buckets; wrong guesses continue to be throttled with `429`/`Retry-After`. Evidence: `TestLoginRateLimitProgressivePerAccountAndAudit`, `TestLoginCorrectPasswordSucceedsWhileAccountThrottled`.
- **Reverse proxies do not collapse clients into one bucket.** `TRUSTED_PROXIES` (comma-separated IPs/CIDRs) gates `X-Forwarded-For`; forwarded headers are ignored unless the direct peer is trusted, the rightmost untrusted hop is used, and malformed headers map to a stable fail-closed bucket. Invalid config fails startup. Evidence: `TestTrustedProxiesConfigAndClientSource`, `TestLoginRateLimitBehindTrustedProxyIsPerClient`, `TestLoginRateLimitIgnoresForwardedHeadersWithoutTrustedProxy`.
- **Rate limiter memory and IPv6 abuse are bounded.** Limiter entries are capped at 4096 with idle pruning and oldest-entry eviction; IPv6 client keys are grouped by `/64` (IPv4-mapped IPv6 normalized to IPv4). Evidence: `TestRateLimiterBoundsEntriesAndPrunesIdleKeys`, `TestLoginRateLimitGroupsIPv6ByPrefix`.
- **Encrypted backup chunks are bound to their archive.** Format `MPBAE2` writes a random 16-byte archive ID in the header and uses archive ID, chunk index and final-chunk flag in every chunk's AES-256-GCM AAD; cross-archive chunk swaps, reordering, truncation and appending fail `ErrDecrypt` without writing plaintext. Older format archives fail closed and must be recreated. Evidence: `TestSealStreamGivesUniqueArchiveIDsAndBindsChunksToArchive`.
- **No per-request tenant policy query.** Workspace count/sole-workspace checks are cached for 5 seconds, invalidated immediately after registration and workspace creation, use a generation guard against stale writes, never cache errors, and fail closed on verification failures. Evidence: `TestTenantPolicyCachesInventoryAndInvalidatesOnWorkspaceCreation`, `TestManagedAPIKeyAuthenticationScopeTenantAndAudit`.
- **Windows single-writer and test portability.** Windows uses `LockFileEx`/`UnlockFileEx` so the kernel releases the lock after a crash without manual deletion (Unix keeps `flock`); the fallback marker remains only for platforms with neither. Test server constructors close the server via `t.Cleanup` to release Windows locks before `TempDir` cleanup, and the stale-temp symlink assertion adapts when symlink creation is unavailable on Windows. Evidence: `TestLockReleasedWhenOwningProcessExitsWithoutRelease`, `TestSingleWriterLockAcrossIndependentProcesses`, `TestCleanupStaleTempsAgeOwnershipAndRegularOnly`; Windows packages cross-compile with `GOOS=windows go build ./...` and `go test -c` (Windows runtime tests were not executed in this environment because no Windows Go toolchain is installed).

## Findings status and evidence

| Finding | Status | Implementation / evidence | Tests |
| --- | --- | --- | --- |
| Tenant isolation (P0) | **Partially fixed; P0 open for mutually untrusted workspaces** | `ALLOW_MULTI_TENANT` defaults false. Single-tenant mode verifies the sole workspace and rejects mismatched/unverifiable identities; when multiple workspaces exist, all unscoped file-backed research/import/ingest endpoints fail closed with `503 file_stores_single_tenant_only`. Audit/ingest records carry server-derived `tenant_id`, `resource`, `tx_id`; client-supplied tenant fields are rejected or ignored. Workspace inventory checks are cached for 5 s (invalidated on registration/workspace creation, errors not cached). File stores themselves still have no tenant column/path and are shared within the sole workspace. | `TestTenantPolicySingleTenantFailClosed`, `TestTenantPolicyMultiTenantDisablesUnscopedFileStores`, `TestTenantPolicyCachesInventoryAndInvalidatesOnWorkspaceCreation`, `TestAuditAttribution*`, `TestRunPersistsTrustedTenantAttribution`, PostgreSQL account/API-key integration tests |
| PostgreSQL backup (P1) | **Fixed with operational limits** | `mp-backup` includes an atomic `pg_dump` when PostgreSQL backup is requested and fails closed if unavailable; restore applies `pg_restore --single-transaction --exit-on-error`, redacts credentials from errors, preserves the dump on failure. Optional archive encryption uses a key supplied outside the repository; format `MPBAE2` binds a random archive ID, chunk index and final marker into every chunk AAD, rejecting cross-archive chunk swaps/reordering/truncation/appends. | `TestBackupIncludesPostgresDumpExcludesTransientAndEncrypts`, `TestBackupMissingPostgresDumpFailsClosed`, `TestSealStreamGivesUniqueArchiveIDsAndBindsChunksToArchive`, `TestIntegrationPostgresDumpRestoreRoundTrip`, `TestIntegrationPostgresRestoreFailureIsAtomic`, `TestDumpAndRestorePostgresNoSecretsInArgs` |
| Global backup consistency (P1) | **Partially fixed; requires quiescence** | Backup excludes `.write.lock`/marker and all temp artifacts (dot and legacy store naming), detects files changing during backup and fails without publishing a valid archive, verifies gzip trailer/trailing bytes, stages restore atomically. Cross-store consistency still requires stopping the writer (or volume snapshot); no MVCC across filesystem + PostgreSQL. | `TestBackupDetectsConcurrentModificationAndLeavesPartialOutputInvalid`, `TestRestoreCleansStagingOnTruncatedArchive`, `TestCreateAuditInsideDataDirArchivedOnce`, archive hardening tests |
| Authentication controls (P1) | **Partially fixed** | Login/register progressive rate limiting with `429` + `Retry-After` + secret-free audit; limiter bounded at 4096 entries, IPv6 grouped by `/64`, `TRUSTED_PROXIES` selects rightmost untrusted `X-Forwarded-For` hop (forwarded headers ignored by default, malformed input fails closed); account-wide bucket does not reject correct credentials; login/register require success audit before setting a session cookie (failure returns `500`, no cookie, session revoked); failed auth audited without raw secrets/emails; PBKDF2-HMAC-SHA256 raised to 600,000 iterations with lazy rehash on login; managed PostgreSQL API keys support create/list/rotate (grace)/revoke, hashed secrets, scope checks, legacy static-key precedence/import, per-key tenant binding. Remaining: process-local rate limiter, static env keys authoritative, no MFA/password reset/email verification. | `TestLoginRateLimitProgressivePerAccountAndAudit`, `TestLoginCorrectPasswordSucceedsWhileAccountThrottled`, `TestLoginAuditFailureRevokesSessionAndSetsNoCookie`, `TestRegisterAuditFailureRevokesSessionAndSetsNoCookie`, `TestTrustedProxiesConfigAndClientSource`, `TestLoginRateLimitBehindTrustedProxyIsPerClient`, `TestLoginRateLimitIgnoresForwardedHeadersWithoutTrustedProxy`, `TestLoginRateLimitGroupsIPv6ByPrefix`, `TestRateLimiterBoundsEntriesAndPrunesIdleKeys`, `TestRegisterRateLimitedPerSource`, `TestManagedAPIKey*`, `TestStaticAPIKeys*`, `accounts/apikeys_integration_test.go` |
| Crash recovery / WAL (P1) | **Fixed for ingestion; direct import residual window documented** | Durable `ingest-journal` states `PREPARED -> APPLYING -> COMMITTED` with `ROLLING_BACK/ROLLED_BACK/RECOVERY_REQUIRED`; startup `Recover()` restores exact pre-images, removes incomplete receipts (including crash after receipt write before commit), is idempotent, and fails closed on corrupt journals/symlinks/unknown states. Bars temp writes fsync before rename. Direct single-symbol CSV import has no WAL between CSV rename and metadata failure rollback (rollback is attempted and failure is explicit). | `TestRecoverRollsBackIncompleteApplyIdempotently`, `TestRecoverCorruptAndInvalidJournalsFailClosed`, `TestSubprocessTerminationDuringMultiSymbolIngestionRecovers`, `TestSubprocessTerminationDuringMetadataPublicationRecovers`, `TestRunRollbackFailureLeavesRecoveryRequiredJournal`, `TestImport*Rollback*` |
| Audit append failures (P1) | **Fixed for API mutations** | Required audit events in account, API-key, assistant and research/ingest mutation paths fail the operation (`500 audit_persist_failed` / rollback); audit logger records sticky failure and `/readyz` fails until repaired/restarted. Events include trusted tenant/resource/tx attribution and never secret material. Audit storage remains a local JSONL file without rotation and is only serialized per process. | `TestAuditPersistFailureIsReportedAndReadinessFails`, `TestRunRollsBackWhenRequiredAuditFails`, `TestReadyzAuditFailure`, `TestInvalidAPIKeyAndSessionAreAuditedWithoutSecrets`, attribution tests |
| Multi-process writes (P2) | **Partially fixed (single replica enforced)** | Server startup acquires an OS advisory lock `<DATA_DIR>/.write.lock` (`flock` on Unix, `LockFileEx`/`UnlockFileEx` on Windows); a second process fails closed `single-writer lock unavailable`; the kernel releases the lock on process exit/crash on both Unix and Windows, so no manual `.held` deletion is needed. The O_EXCL marker fallback is retained only for platforms with neither API. No HA, fencing, or shared-filesystem distributed lock. | `TestSingleWriterLockAcrossIndependentProcesses`, `TestSingleWriterLockRejectsConcurrentProcessAndReleasesOnClose`, `TestLockReleasedWhenOwningProcessExitsWithoutRelease` |
| Sub-epsilon partial flips (P2) | **Fixed** | Fill round-trip consumption uses `qty > 0` and snaps residue; independent hand fixture verifies partial short flip and charges. | `TestRoundTripsProcessesSubEpsilonQuantity`, `TestIndependentPartialFlipAndChargeFixture`, `TestRoundTripsTinyPartialFlip*` |
| ID validation / listing (P2) | **Fixed** | Canonical receipt/import ID regex + numeric suffix bounds and timestamp validation; exclusive atomic publication; numeric suffix ordering; embedded ID consistency. | `TestReceiptListing*`, `TestImportListing*`, ID mismatch/suffix tests |
| Atomic temp cleanup (P2) | **Fixed** | Shared `atomicfile.IsTempName` recognizes dot-prefixed and legacy store temp names; startup cleanup removes stale temps for all store directories; backup excludes them; temp writes fsync before publish across bars/meta/snapshots/instruments/journal/reviews/runs/watchlists. | `TestIsTempNameCoversStoreTempPatterns`, `TestCleanupStaleTempsRemovesLegacyStoreTemps`, `TestCleanupStaleTempsAgeOwnershipAndRegularOnly` |
| Corrupt listing (P2) | **Fixed (fail closed)** | Corrupt receipt/import/bar/run stores return structured store errors and explicit HTTP `store_corrupt` instead of skipping or partial listings. | `TestCorruptStoresReturnStoreCorrupt`, `TestReceiptListingValidatesEntriesAndReportsCorruption`, `TestImportListingValidatesEntriesAndReportsCorruption`, `TestListAndLoadRejectCorruptAndSymlinkStores` |
| Rust golden vectors (P2) | **Fixed** | Independent Python-generated golden vectors for engine calculations, payoff and indicators validated against engine output. | `engine_golden.rs`, `indicators_golden.rs` |

## Failure-injection and concurrency suite

| # | Scenario | Test / evidence | Persistent-state assertion |
| --- | --- | --- | --- |
| 1 | Concurrent receipt writers with same generated ID | `TestConcurrentIdenticalDeliveriesKeepEveryReceipt` | Every receipt file persisted with unique suffix; list count/order complete |
| 2 | Concurrent tradebook import writers | `TestConcurrentTradebookImportsPersistDistinctRecords` | Both import JSON files persisted, unique IDs, reloadable, no temp leftovers |
| 3 | Independent API processes sharing DATA_DIR | `TestSingleWriterLockAcrossIndependentProcesses`, `TestLockReleasedWhenOwningProcessExitsWithoutRelease` | Lock held while owner alive, second process rejected, lock acquirable after owner exits/crashes without manual deletion |
| 4 | Concurrent direct bar import and ingestion | `TestConcurrentDirectBarImportAndIngestionStayConsistent` | Both bar rows preserved, committing journal, one receipt, no temp files |
| 5 | Process termination during multi-symbol ingestion | `TestSubprocessTerminationDuringMultiSymbolIngestionRecovers` | Post-crash partial CSV + APPLYING journal; fresh recovery restores exact CSV/meta pre-images and rolls journal back |
| 6 | Process termination during metadata publication | `TestSubprocessTerminationDuringMetadataPublicationRecovers` | Torn metadata/replaced CSV/partial receipt cleaned/restored; journal ROLLED_BACK |
| 7 | Receipt publication failure | `TestRollbackWhenReceiptCannotBeWritten` | Bars restored, journal ROLLED_BACK, no receipt persisted |
| 8 | Disk-full simulation | `TestImportDiskFullDuringMetadataSyncRollsBackCSV`, `TestRunJournalWriteFailureAbortsBeforeBarsAndRecovers`, audit failing writers | Pre-image files unchanged, no temp files, journal PREPARED/rolled back |
| 9 | Rollback failure | `TestRunRollbackFailureLeavesRecoveryRequiredJournal`, `TestImportRollbackFailureReportsAndPreservesOperatorVisibleState` | Journal RECOVERY_REQUIRED with diagnostic / explicit error; sabotage remains operator-visible; recovery completes after repair |
| 10 | Corrupt receipt listing | `TestReceiptListingValidatesEntriesAndReportsCorruption`, `TestReceiptRejectsEmbeddedIDMismatch` | Listing fails with store error; corrupt file remains untouched for diagnosis |
| 11 | Corrupt import listing | `TestImportListingValidatesEntriesAndReportsCorruption`, `TestImportRejectsIDMismatch` | Listing fails closed with structured error |
| 12 | Backup while data is modified | `TestBackupDetectsConcurrentModificationAndLeavesPartialOutputInvalid` | No published archive; incomplete output fails verify; source retains mutation; no artifacts in DATA_DIR |
| 13 | PostgreSQL restore failure | `TestIntegrationPostgresRestoreFailureIsAtomic` | `--single-transaction` leaves original row/view intact; secret redacted; dump unchanged; no leftovers |
| 14 | Audit append failure | `TestAuditPersistFailureIsReportedAndReadinessFails`, `TestRunRollsBackWhenRequiredAuditFails`, `TestLoginAuditFailureRevokesSessionAndSetsNoCookie`, `TestRegisterAuditFailureRevokesSessionAndSetsNoCookie` | Mutation rolled back or 500 without cookie; login/register audit failure revokes newly created session; sticky readiness failure; no partial state |
| 15 | Login brute-force attempts | `TestLoginRateLimitProgressivePerAccountAndAudit`, `TestLoginCorrectPasswordSucceedsWhileAccountThrottled`, `TestLoginRateLimitBehindTrustedProxyIsPerClient`, `TestLoginRateLimitIgnoresForwardedHeadersWithoutTrustedProxy`, `TestLoginRateLimitGroupsIPv6ByPrefix`, `TestTrustedProxiesConfigAndClientSource`, `TestRateLimiterBoundsEntriesAndPrunesIdleKeys`, `TestRegisterRateLimitedPerSource` | `429` with `Retry-After` for wrong guesses; correct password still succeeds; proxy clients isolated when trusted, spoofed forwarded headers ignored/rightmost-untrusted; IPv6 `/64` grouping; limiter memory bounded; audit records rate-limit events without secrets |
| 16 | API-key revocation | `TestManagedAPIKeyManagementEndpoints`, `apikeys_integration_test.go` | Revoked key no longer authenticates; status/revoked_at persisted; audit event recorded |
| 17 | Cross-tenant reads/writes | `TestTenantPolicySingleTenantFailClosed`, `TestTenantPolicyMultiTenantDisablesUnscopedFileStores`, accounts/API-key integration tests | Mismatched/unverifiable tenants rejected; unscoped file stores unavailable with >1 workspace; cross-tenant account/API-key operations forbidden/not found |
| 18 | Sub-epsilon partial flips | `TestRoundTripsProcessesSubEpsilonQuantity`, `TestIndependentPartialFlipAndChargeFixture` | Round trips and charge allocation retain tiny quantities; residuals zeroed |
| 19 | Cross-archive encrypted backup chunk swap | `TestSealStreamGivesUniqueArchiveIDsAndBindsChunksToArchive` | Two archives get unique header IDs; splicing B's chunk into A fails `ErrDecrypt` and writes no plaintext |

## Verification executed

- Go (post-review changes): `gofmt` clean on changed files, `go vet ./...`, `go test ./...`, `go test -race ./...` - all packages passed against the updated auth/rate-limit/cache/backup/filelock code.
- Go + PostgreSQL 16.16 disposable cluster: `TEST_DATABASE_URL='postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable' go test ./...` - all packages passed, including opt-in account/API-key/PostgreSQL backup restore tests. Test clusters/databases/schemas were isolated per test and cleaned up.
- Windows compile check: `GOOS=windows GOARCH=amd64 go build ./...` and `go test -c` for `internal/filelock` and `internal/httpapi` passed. Windows runtime tests were not executed because no Windows Go toolchain is installed; Linux `go test -race` exercised the same filelock crash-release test.
- Rust (`services/engine-rs`): `cargo fmt --check`, `cargo clippy --all-targets --all-features -- -D warnings`, `cargo test`, `cargo build --release` - passed (85 lib + 17 bin + 3 integration tests).
- Web (`services/web`): `npx tsc --noEmit`, `npm test`, `npm run build` - passed (13 files / 81 tests).
- End-to-end: `scripts/smoke-backtest-v2.sh` - 199 passed, 0 failed (run with CRLF stripped to a temp copy because the Windows working copy has CRLF line endings).
- Container: `docker build --build-arg APP_VERSION=ci -t marketpulse-ai:ci .` and CI smoke checks (health, SPA, 401 auth, meta, payoff) - container smoke OK.

## Remaining risks (open)

1. **P0 - File-backed stores remain unscoped single-tenant state.** Loading with multiple workspaces disables file-backed endpoints (`503 file_stores_single_tenant_only`), and single-tenant mode rejects mismatched tenants, but data has no `tenant_id` column/path. Deploy one workspace per data directory/instance. Next action: migrate bars/runs/journal/reviews/watchlists/instruments/fills/receipts/audit to tenant-scoped storage with cross-tenant tests.
2. **P1 - Backup snapshot requires quiescence.** Backup detects concurrent file changes per file but is not an atomic cross-store/PG snapshot; encryption/signing is optional and key management is operator-supplied. Stop the writer or snapshot volume + consistent `pg_dump` for point-in-time recovery. Next action: coordinated quiesce/checkpoint or database-backed state.
3. **P1 - Authentication/process controls remain single-process.** Rate-limit state is in-memory (bounded at 4096 entries, IPv6 `/64`, resets on restart), static env keys remain authoritative and cannot be revoked per-key without restart, managed keys require PostgreSQL, no MFA/reset/email verification. Reverse-proxy client attribution requires explicitly configuring `TRUSTED_PROXIES`; without it all clients behind a proxy share the proxy's source bucket. Correct credentials remain usable under targeted account lockout, but wrong guesses from an already-blocked source are rejected before verification. Next action: distributed limiter/identity provider features.
4. **P1 - Crash window on direct single-symbol bar import.** CSV rename precedes metadata rename; on metadata failure rollback restores both, but a process kill between them can leave new CSV with old metadata (no journal). Next action: apply same WAL/journal to direct imports or write CSV+meta as one durable record.
5. **P1/P2 - Audit durability semantics.** Audit is a local append-only JSONL; an append success followed by a crash before COMMITTED journal write can leave a success-looking audit line for a delivery that recovery rolls back. Audit file is not rotated/signed. Next action: recovery audit reconciliation and rotation/shipping.
6. **P2 - Single replica only / no HA.** `.write.lock` uses kernel locks (`flock` on Unix, `LockFileEx` on Windows; O_EXCL marker fallback only on other platforms); locks are advisory/node-local unless the volume supports them, and there is no fencing for rolling deploys or shared filesystems. Next action: fenced single-writer service or move mutable state to PostgreSQL.
7. **P2 - Stored record tampering.** Receipt/import IDs and structure are validated and listing fails closed, but records have no content checksum/signature envelope. Next action: add hash chain/signature if adversarial storage tampering is in scope.
