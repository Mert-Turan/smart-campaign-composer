# Smart Campaign Composer | Architecture decisions

Design baseline before implementation. Every check below is pending. Record measurements, commands and limitations when tests run. [REQUIREMENTS.md](REQUIREMENTS.md) defines the case obligations. The policies below are project choices.

## D1 · One application codebase, separate processes · R01–R02, R12–R14

Use Vue 3 with TypeScript, a Go API and worker from one codebase, PostgreSQL and a separate mock HTTP provider. Vue satisfies both the case and the email. SSE suits one-way draft and progress updates. Ordinary HTTP handles edits and approval. On reconnect, fetch current server state and ignore stale events by revision. WebSockets would add a bidirectional protocol without a current need.

Keep Compose responsible for seed, migrations, readiness and test dependencies. Use repeatable, synthetic data. Check a clean boot, a second boot without duplicates and a browser reload mid-send.

## D2 · Two model calls per successful initial generation · R03–R07, R13

1. Extract an allowlisted audience rule and explicit offer terms. Validate operators, values, nesting and types in Go. Compile parameterized queries. Cross-check an explicit discount against the original brief as well as the generated copy. Two model outputs can agree on the wrong percentage. Surface conflicts or unsupported targeting for revision. No second call without eligible deliveries.
2. Stream SMS and email together. Surface only provisional plain text until the complete structured result validates. A content-only retry may reuse a still-current validated segment. Regenerating one channel must preserve edits to the other. Discard late responses for older revisions. Manual edits and dispatch never invoke the model.

A combined request could reduce latency and repeated input tokens. Two stages enable early audience feedback and isolate content failures. No latency or cost savings are assumed. Document the mock's supported brief patterns and reject unsupported ones explicitly. Keep the same contract and validation for both adapters. An absent key selects mock mode. A live error must remain visible.

**Check** — Start evaluations on day 2. Compare exact customer IDs, channel counts, offer and rendered lengths against independent expectations. Include alternate cities, no matches, injection, an interrupted stream and a 30% brief with a 20% output. Live trials are optional and require a configured API key and explicit approval. Mock evidence establishes contract behavior only.

## D3 · Audience and personalization · R03, R05–R08

For the cart example, freeze preview time T in UTC. Include both ends of [T − 720 hours, T]. Require a non-empty cart and no purchase at or after the latest addition through T. Prior purchasers and people with no purchases can qualify. Show this interpretation, including the non-empty-cart condition, in the preview. It narrows the example audience and must never apply to unrelated campaigns.

Use a separate greeting field for `{{first_name}}`. Keep the SMS and email bodies and email subject free of placeholders. Render names literally, escape HTML and never expand inserted text again. Whitespace-only names count as missing. Use Unicode code points after rendering, rather than byte counts or carrier billing units. Show the two variants with counts per channel. Use neutral copy for a missing or overflowing name. Block invalid neutral copy. Rejecting an entire campaign for an outlier or sizing all content to its longest name would penalize everyone.

Edits invalidate the preview. At approval recheck current audience membership, names, consent and assignments against the reviewed snapshot, including intervening purchases. Require review if anything relevant changed. Freeze recipients and rendered messages together. For queued cart reminders suppress new sends after purchase or an empty or unverifiable cart. Recheck consent before every attempt. An in-flight request cannot be recalled. Resolve ambiguous earlier attempts under D6.

**Check** — Use the six-row PLAN fixture, exact time boundaries and a 5,000-person cohort with one overflowing name. Test a missing name, literal braces, a stale approval and a purchase between two channel attempts. A changed name after approval cannot mutate an approved payload.

## D4 · Durable PostgreSQL jobs · R08–R11

Transition the reviewed revision to approved and insert jobs in one transaction. Enforce uniqueness on campaign, recipient and channel. A repeated approval returns the existing outcome. This avoids a separate broker and the failure gap between approval and enqueue.

Claim due work with FOR UPDATE SKIP LOCKED and a short transaction. Store an expiring lease and a fresh ownership token. Keep the HTTP timeout shorter than the lease with margin. Recheck ownership before sending. Guard completion by token and expiry so a late worker cannot overwrite a newer result. Never hold a database transaction over HTTP. Reclaim expired work and reconcile any attempt that may have left the process. Lease expiry alone cannot prevent external duplicates.

**Check** — Race two approvals and workers. Kill one after acceptance, restart the provider, reclaim the lease and attempt a stale completion. Expect one durable provider acceptance per key.

## D5 · Pace dispatch in PostgreSQL and verify rolling windows · R09, R11

The ceiling is 100 attempts per channel in every half-open second [t, t + 1s), across campaigns, workers and retries. Start at approximately 90 attempts/s per channel, using a minimum gap of 11,112 microseconds between grants. This sacrifices peak throughput for spacing. It is a tuning choice, not a hard arrival guarantee.

Keep one next-eligible timestamp per channel. In a short transaction lock that row, read clock_timestamp() after acquiring the lock and grant only when due. Advance from current time, never from an overdue timestamp. Otherwise release the lock and wait outside the transaction. Never build up catch-up credits or reserve a batch of future permits. Recheck freshness, lease and eligibility just before HTTP. Discard stale grants and reacquire. Fail closed when coordination is unavailable.

A sliding-window log permits bursts and requires atomic count-and-insert plus cleanup. A per-worker limiter multiplies capacity. Redis would add another service without fixing a pause between a grant and HTTP. Pacing simplifies coordination but lock contention may reduce throughput. A worker can still stall after its final check, and network jitter can bunch arrivals.

**Check** — Record grant, HTTP start and provider receipt times separately. With two workers, multiple campaigns, both channels and retries, pause a worker after its grant and inject network jitter. Sort each channel's timestamps independently per measurement point. Any 101 consecutive events spanning less than one second violate that window. Report the peak, throughput and lock waits. Treat any overshoot as a failed test. Revisit dispatch coordination or reduce the target and rerun before claiming compliance. A passing run is evidence for that workload only.

[PostgreSQL row locking](https://www.postgresql.org/docs/current/sql-select.html#SQL-FOR-UPDATE-SHARE) · [PostgreSQL time functions](https://www.postgresql.org/docs/current/functions-datetime.html#FUNCTIONS-DATETIME-CURRENT)

## D6 · Resolve uncertain outcomes by delivery key · R08–R12

Persist a stable key and immutable payload per logical delivery. The mock provider durably records acceptance before responding, rejects reuse with different content and returns the original result on identical retries. Expose read-only status by key. An acceptance means the provider accepted the job, not that a handset received it.

| Situation | Action |
| --- | --- |
| Definitive rejection before acceptance | Retry only transient failures. Honor Retry-After in seconds or HTTP-date form. For invalid headers use bounded exponential backoff with jitter. |
| Timeout, lost response or crash after dispatch | Look up the key. Record an existing acceptance. If still eligible and within retry budget, retry only with the same key and payload. |
| Consent withdrawn or cart disqualified | Stop new sends. Mark skipped only if no prior attempt could have succeeded. Reconcile earlier uncertain attempts by status lookup. |
| Retries exhausted | Record failed only for definitive failure. Keep unresolved outcomes unknown and allow later reconciliation. |

A missing key during an in-flight request does not establish rejection. Without provider-side deduplication, retrying an ambiguous attempt can duplicate a message. Without lookup, the final state may remain unknown. Include unknown in dashboard totals and metrics without personal labels.

**Check** — Accept and drop the response, then revoke consent before retry. Expect no additional send, an accepted result if lookup confirms it, and unknown if lookup is inconclusive. Also verify a worker crash, a permanent rejection and both Retry-After formats.
