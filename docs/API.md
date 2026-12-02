# API reference

All domain routes are prefixed with `/api/v1` and use JSON. Send an opaque
session token after registration or login as `Authorization: Bearer <token>`.

| Method | Path | Purpose |
| --- | --- | --- |
| `POST` | `/auth/register` | Create an account and session. |
| `POST` | `/auth/login` | Create a session for an existing account. |
| `POST` | `/auth/refresh` | Rotate a one-time refresh token and return a new session. |
| `POST` | `/auth/sign-out` | Revoke the authenticated device session. |
| `POST` | `/auth/sign-out-all` | Revoke every session for the authenticated user. |
| `GET` | `/groups` | List groups visible to the signed-in user. |
| `POST` | `/groups` | Create a group. |
| `PATCH` | `/groups/{groupID}` | Change owner-only group settings. |
| `POST` | `/groups/{groupID}/members` | Invite a member; owner only. |
| `PATCH` | `/groups/{groupID}/members/{memberID}` | Edit owner-managed identity data or the authenticated member's own salary consent. |
| `DELETE` | `/groups/{groupID}/members/{memberID}` | Remove a non-owner member; owner only. |
| `POST` | `/groups/{groupID}/expenses` | Record an equal, percentage, salary-weighted, or exact-split expense, with one or more payers and optional `replaces_expense_id`. |
| `POST` | `/groups/{groupID}/expenses/{expenseID}/reversals` | Record an immutable compensating reversal for a posted expense. |
| `POST` | `/groups/{groupID}/settlements` | Record a manual settlement for the owner in a personal group (optional `replaces_settlement_id`). |
| `POST` | `/groups/{groupID}/settlements/received` | Confirm a full or partial payment received by the authenticated creditor (optional `replaces_settlement_id`). |
| `POST` | `/groups/{groupID}/settlements/{settlementID}/reversals` | Record an immutable compensating reversal for a posted settlement. |
| `POST` | `/offline-sync/groups` | Opt-in idempotent merge of local SQLite groups, expenses, settlements, and reversals. |
| `GET` | `/contacts` | List the authenticated user's saved contacts. |
| `POST` | `/contacts` | Save the authenticated user's contacts. |
| `DELETE` | `/contacts/{contactID}` | Remove a saved contact. |
| `POST` | `/contacts/matches` | Match normalized Mexican phone numbers (up to 500) against registered users. |
| `GET` | `/groups/{groupID}/unpaid` | Load projected group balances. |
| `GET` | `/status` | Load cross-group bilateral balances by contact. |
| `POST` | `/assistant/expenses/parse` | Parse free text and/or an in-memory receipt image (JPEG/PNG/WebP, max 4 MiB) into a validated MXN centavo expense draft without mutating the database. |
| `GET` | `/group-invitations` | List the authenticated user's pending invitations. |
| `POST` | `/group-invitations/{groupID}/response` | Accept or decline the authenticated user's pending invitation. |
| `GET` | `/payment-providers` | List active payment provider metadata (unauthenticated read-only). |
| `POST` | `/payment-requests` | Create a durable **simulated** request matching a debtor's current bilateral balance with the authenticated creditor. |
| `POST` | `/payment-requests/{requestID}/simulate` | Confirm a simulator event as the debtor; this is not a real transfer. |

Assistant drafts summarize several independent expenses from one message into a
single combined total and return a `multiple_expenses_combined` ambiguity. When
several members paid the full amount and no other participants are named, those
payers become the draft participants. Drafts remain non-authoritative until the
user confirms the expense.

## Idempotent commands

The following commands accept an `Idempotency-Key` header containing
1–128 bytes:

| Command | Key requirement |
| --- | --- |
| `POST /groups` | Optional; same key and payload replays the original group result. |
| `POST /groups/{groupID}/members` | Optional; same key and payload replays the original group result. |
| `POST /groups/{groupID}/expenses` | Optional; same key and payload replays the original expense result. |
| `POST /groups/{groupID}/expenses/{expenseID}/reversals` | Optional; same key and payload replays the original reversal result. |
| `POST /groups/{groupID}/settlements` | Optional; same key and payload replays the original settlement result. |
| `POST /groups/{groupID}/settlements/received` | Optional; same key and payload replays the original received-payment result. |
| `POST /groups/{groupID}/settlements/{settlementID}/reversals` | Optional; same key and payload replays the original reversal result. |
| `POST /group-invitations/{groupID}/response` | Optional; same key and payload replays the original response. |
| `POST /contacts` | Optional; same key and payload replays the original saved-contact result. |
| `POST /payment-requests` | Required; same key and payload replays the original payment-request result. |

For commands marked optional, omitting the header preserves the previous
behavior and treats every request as a new intent. Keys are scoped to the
authenticated user, command, and group when applicable. Reusing a key with a
different payload returns `409 idempotency_key_conflict`. Successful command
outcomes are retained for seven days by default; deployments can override this
with a positive Go duration in `IDEMPOTENCY_RETENTION`. After an outcome expires,
the same key can create a new command, so clients should use a unique key for
each user intent and reuse it only for retries.

Every member object returned in a group or invitation includes a persisted
`role` of `owner` or `member`. See the authorization matrix in
[`SECURITY.md`](SECURITY.md#group-authorization-matrix) for the permissions and
membership-state requirements applied to these routes.

Expense creation accepts ordered `payers`, each with `member_id` and positive
integer `amount_cents`. Their total must be at least `amount_cents`, and all
payers must be active group members. `split_overpayment` defaults to `true`:
when it is true, money paid above the entered total is included in the group
balances. When it is false, every payer contribution must be supplied and the
excess is retained by those payers proportionally to their contributions. It
does not create debt, and is stored as immutable retained-overpayment data for
future financial statistics. The legacy `payer_id` remains readable for
historical single-payer expenses; new clients should send and display `payers`.
Group responses expose `paid_amount_cents`, `overpayment_cents`,
`split_overpayment`, and (when retained) ordered `retained_overpayments` so
clients can report distributed and retained excess separately.

For `split_mode: "exact"`, creation also requires ordered `shares`, each with
`member_id` and non-negative integer `amount_cents`. A share is that
participant's consumption, separate from a payer contribution. Each active
participant must occur exactly once, and all shares must allocate every
centavo of the entered expense total. The server rejects duplicate,
missing, inactive, negative, under-allocated, and over-allocated shares.

For `split_mode: "percentage"`, creation requires ordered `percentages`, each
with `member_id` and positive integer `percentage_bps` (`1..10000`, where
`100` = `1.00%`). Every participant must appear once and basis points must sum
to `10000`. The server computes final centavo shares via largest-remainder
allocation (breaking ties in `participant_ids` order) and persists both basis
points and immutable centavo shares.

`POST /groups/{groupID}/expenses/{expenseID}/reversals` and
`POST /groups/{groupID}/settlements/{settlementID}/reversals` negate a posted
record once without deleting it. Each takes `{ "reason": "..." }` (`1..500`
characters) and returns `409 already_reversed` if the target record was already
reversed. A subsequent replacement expense or settlement may link to the
reversed entry in the same group via `replaces_expense_id` or
`replaces_settlement_id`.

`POST /groups/{groupID}/settlements` records an immutable settlement from the
authenticated group owner (`from`) to another member (`to`) in a personal
group. The body takes `member_id` to name the recipient and an optional
integer `amount_cents`:

- without `amount_cents`, the owner records the entire current bilateral
  obligation they owe the named member (the previous behavior, still supported);
- with `amount_cents`, the owner may record any positive MXN centavo amount
  up to the current obligation. Zero, negative, and fractional amounts are
  rejected, an amount above the outstanding balance returns
  `422 validation_failed` ("amount exceeds the outstanding balance"), and the
  validated read plus the insert share one transaction per group so
  concurrent partial settlements can never overpay.

Each accepted amount creates a new immutable settlement row; repeated payments
reduce the derived balances without changing expense history.

`POST /groups/{groupID}/settlements/received` records money the authenticated
user says they received from a debtor. The body takes `debtor_member_id` and an
optional positive integer `amount_cents`; omitting the amount confirms the
entire outstanding bilateral amount. In a shared group, the authenticated
member must be the creditor for that exact relation. In a personal group, only
the owner may record the receipt. Requests are serialized per group and
revalidated against the current ledger before an immutable settlement is
written. An optional `Idempotency-Key` replays the original result safely.
This is a manual ledger confirmation, not evidence that a bank transfer
occurred.

`POST /payment-requests` is intentionally not a real payment operation. It
requires a valid session, shared-group access, a payload with `group_id`,
`debtor_id`, positive `amount_cents`, `currency: "MXN"`, and `description`,
and an amount matching the debtor's exact outstanding bilateral balance with
the authenticated creditor. The returned deep link is a simulator artifact and
does not settle a balance. It also requires an `Idempotency-Key` header (1–128
bytes). A retry with the same authenticated user, key, and payload returns the
original request; a key reused with another payload returns
`409 idempotency_key_conflict`.

The debtor confirms a demo through `POST /payment-requests/{requestID}/simulate`
with `{ "provider_event_id": "opaque-demo-event" }`. A provider event ID is
unique per provider: callbacks may be retried safely and create at most one
immutable settlement. This route is authenticated, accepts no claim that money
moved, and is only the deterministic simulator boundary.

## Correlation IDs and errors

Every response includes `X-Correlation-ID`. A caller may send that header with
1 to 64 ASCII letters, digits, hyphens, underscores, periods, or colons. The
API echoes a valid value; otherwise it generates a new opaque ID. Include the
response ID when reporting a failed request. Logs contain the same ID but do
not contain authorization tokens, phone numbers, request bodies, or financial
descriptions.

Failures use this version 1 envelope:

```json
{
  "version": "1",
  "code": "validation_failed",
  "message": "invalid group settings",
  "fields": {
    "name": "required"
  },
  "error": "invalid group settings"
}
```

`code` is the stable value clients branch on. `message` is safe for display but
may be reworded or localized. `fields` is optional and its values are stable
machine-readable reasons. The deprecated `error` string mirrors `message` for
one beta-version compatibility window; new clients must not branch on it.

| Code | Typical status | Meaning |
| --- | --- | --- |
| `invalid_json` | 400 | The JSON body is malformed, too large, or contains unsupported fields. |
| `request_limit_exceeded` | 400 | A bounded collection exceeds its allowed size. |
| `authentication_required` | 401 | The access token is missing, invalid, expired, or revoked. |
| `invalid_credentials` | 401 | Login credentials were rejected. |
| `invalid_refresh_token` | 401 | A refresh token is invalid, expired, reused, or revoked. |
| `resource_not_found` | 404 | The resource is missing or intentionally hidden from this user. |
| `email_already_registered` | 409 | Registration conflicts with an existing account. |
| `idempotency_key_required` | 400 | A payment-request creation is missing a valid `Idempotency-Key`. |
| `idempotency_key_invalid` | 400 | An optional `Idempotency-Key` exceeds the 1–128 byte limit. |
| `idempotency_key_conflict` | 409 | The key was already used by this user for a different request payload. |
| `already_reversed` | 409 | The expense or settlement already has a compensating reversal. |
| `sync_conflict` | 409 | Offline sync payload conflicts with previously synchronized financial data. |
| `validation_failed` | 422 | Domain or financial input is invalid. |
| `invalid_image` | 422 | Receipt image is invalid base64, exceeds 4 MiB, or is not JPEG/PNG/WebP. |
| `unsupported_currency` | 422 | Extracted receipt or text specifies a non-MXN currency. |
| `unsupported_settlement_receipt` | 422 | Input describes a bank transfer/SPEI settlement rather than a group expense. |
| `unparseable_expense` | 422 | No valid MXN expense amount could be extracted from the input. |
| `rate_limited` | 429 | Per-user request rate limit was exceeded. |
| `internal_error` | 500 | An unexpected server failure occurred; details are logged only server-side. |
| `assistant_unavailable` | 503 | The configured AI assistant provider failed or timed out. |
| `service_unavailable` | 503 | A required service is temporarily unavailable. |

Hidden and missing resources deliberately return the same status, code, and
safe message so authorization checks do not reveal their existence.

Registration, login, and refresh return `access_token`, `refresh_token`,
`access_expires_at`, `refresh_expires_at`, and `user`. Access tokens expire
after 15 minutes. Refresh tokens belong to a 30-day device-session family and
are replaced every time they are used. Reusing a consumed refresh token revokes
the whole family. The deprecated `token` response field mirrors
`access_token` during the bounded legacy-client transition.
