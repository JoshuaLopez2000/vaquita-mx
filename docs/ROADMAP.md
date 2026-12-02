# Roadmap

## Phase 0 — foundation (completed)

- [x] Monorepo layout and documentation.
- [x] Flutter product shell.
- [x] Go API health endpoint.
- [x] Payment-provider interface and simulator.
- [x] API unit tests and container definition.

## Phase 1 — usable group ledger (completed, except account recovery)

- [x] PostgreSQL migrations and repository layer (`0001`–`0013`).
- [x] Registration, login, and rotating refresh sessions.
- [ ] Self-service account recovery and profile/password management.
- [x] Groups, invitations, contacts directory, and membership roles (`owner` / `member`).
- [x] Expenses, multiple payers, distributed vs. retained overpayments, and four split modes (equal, percentage, salary, exact).
- [x] Balance projection with deterministic centavo rounding.
- [x] Offline-first Flutter client with SQLite persistence, opt-in local group sync, and durable outbox replay.

## Phase 2 — settlements & ledger corrections (current)

- [x] Persisted payment requests and command-wide `Idempotency-Key` support.
- [x] Partial settlements, creditor-confirmed receipts, and immutable compensating reversals.
- [x] Simulator callbacks, replay protection, balance revalidation, and background reconciliation job (`FOR UPDATE SKIP LOCKED`).
- [x] Movements feed and per-period financial statistics.
- [ ] Firebase Cloud Messaging reminders.
- [ ] CSV export.

## Phase 3 — production quality (in progress)

- [ ] OpenAPI contract and generated Dart client.
- [x] PostgreSQL integration tests, offline/online parity tests, and property-based money allocation tests.
- [x] Dependency and security scanning in CI plus correlation IDs and structured API error envelopes.
- [ ] Rate limiting, automated backups, observability alerts, and formal security review.
- [ ] Remote staging environment and internal Android distribution.
- [x] Spanish and English localization plus light/dark Material 3 UI polish.
- [ ] Formal accessibility audit.

## Phase 4 — certified provider path

- [ ] Confirm current Banco de Mexico requirements.
- [ ] Complete the applicable registration and certification process.
- [ ] Implement cryptographic signing and secure key custody.
- [ ] Add certified sandbox conformance tests.
- [ ] Enable the live adapter only after formal approval.
