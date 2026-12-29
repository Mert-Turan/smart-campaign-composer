# Smart Campaign Composer | Architecture decisions

Design baseline. Checks are pending unless a **Result** says otherwise. Record measurements, commands and limitations when tests run. [REQUIREMENTS.md](REQUIREMENTS.md) defines the case obligations. The policies below are project choices.

## D1 · One application codebase, separate processes · R01–R02, R12–R14

Use Vue 3 with TypeScript, a Go API and worker from one codebase, PostgreSQL and a separate mock HTTP provider. Vue satisfies both the case and the email. SSE suits one-way draft and progress updates. Ordinary HTTP handles edits and approval. On reconnect, fetch current server state and ignore stale events by revision. WebSockets would add a bidirectional protocol without a current need.

Keep Compose responsible for seed, migrations, readiness and test dependencies. Use repeatable, synthetic data. Check a clean boot, a second boot without duplicates and a browser reload mid-send.

## D2 · Two model calls per successful initial generation · R03–R07, R13

1. Extract an allowlisted audience rule and explicit offer terms. Validate operators, values, nesting and types in Go. Compile parameterized queries. Cross-check an explicit discount against the original brief as well as the generated copy. Two model outputs can agree on the wrong percentage. Surface conflicts or unsupported targeting for revision. No second call without eligible deliveries.
2. Stream SMS and email together. Surface only provisional plain text until the complete structured result validates. A content-only retry may reuse a still-current validated segment. Regenerating one channel must preserve edits to the other. Discard late responses for older revisions. Manual edits and dispatch never invoke the model.

A combined request could reduce latency and repeated input tokens. Two stages enable early audience feedback and isolate content failures. No latency or cost savings are assumed. Document the mock's supported brief patterns and reject unsupported ones explicitly. Keep the same contract and validation for both adapters. An absent key selects mock mode. A live error must remain visible.

**Check** — Start evaluations on day 2. Compare exact customer IDs, channel counts, offer and rendered lengths against independent expectations. Include alternate cities, no matches, injection, an interrupted stream and a 30% brief with a 20% output. Live trials are optional and require a configured API key and explicit approval. Mock evidence establishes contract behavior only.

**Result, first call only** — The model returns three allowlisted conditions and an offer, or a rejection. Go reads city, days and percentage from the brief itself and requires equality, which stops a broadened window or wrong discount. The alternative, trusting any in-range value, would accept 20% for a 30% brief. The cost is that these values must be written explicitly. The mock shares the text reader, so agreement in mock mode proves little. Stubbed wrong outputs test the check. 62 of 62 mock evaluation briefs pass in `make test`.

**Result, second call** — An eligible preview stores the campaign: brief, validated rule and offer, and a snapshot of its recipients. The browser gets an ID and later sends nothing but that ID and text, so targeting runs once and no client-supplied offer or count is trusted. Alternatives: a signed token avoids the tables but approval needs them anyway, and extracting the segment again costs a call and may give another audience. The cost is a write per eligible preview, with no cleanup yet.

**Revisions** — Every valid draft or edit is an immutable row numbered per campaign. Writing requires the latest number, so a late draft cannot replace an edit and approval can name exactly what was reviewed. Invalid content is never stored.

**What the model sees** — Language, percentage and the quoted preferences. Not the raw brief, which leaves less room for injected instructions but also gives a live model less context. Revisit this with real trials.

**Streaming** — The model streams the JSON contract itself, and Go reads field text out of the unfinished document. An adapter for a real model therefore only forwards bytes. Text stays provisional until the complete document passes the strict decoder and the same checks as an edit. The browser reads the stream with `fetch`: `EventSource` cannot POST and reconnects by itself, which would start another generation. A new generation cancels the previous one for that campaign, so a retry never waits for an abandoned request. That registry is per API process. Across processes the revision number still protects the result.

**Semantic checks** — Equal values are not enough: a model can return the standard rule for customers who did purchase. The backend therefore asks a few questions of the brief itself. Is a cart mentioned? Is the purchase negated? Does each window sit with the cart addition rather than the purchase? Is the city excluded? Is there a number nobody explained, or a listed unsupported criterion? A failure returns 422 before any query. Alternatives: a second model call adds cost and can repeat the same mistake, model-quoted evidence enlarges the contract and still trusts the model, and reusing the mock's closed vocabulary would block most natural wording. The word lists in `semantics.go` are deliberately short, so unlisted criteria pass and some harmless wording is blocked. The checks reduce risk and do not guarantee understanding.

**Channels** — Campaigns always use SMS and email. This is an MVP product choice, not a case requirement. If a brief names a channel, every channel name must belong to an un-negated "SMS and email" pair, otherwise the backend returns 422 whatever the model says. The alternative, a list of restrictive words such as "only", would miss any phrasing not on the list. The cost is that harmless mentions of one channel are refused too.

**Cart activity** — A cart mention next to an explicit other activity, such as viewing, emptying or removing, is refused. No specific addition verb is required, so "left items in their cart" still passes, as would an unlisted activity.

**Strict JSON** — Model output and requests reject duplicate keys, differently cased keys, nulls and invalid UTF-8. The standard decoder accepts all four.

**Content preferences** — The model returns tone and length wishes as quotations, and Go accepts only text found in the brief. Quotations avoid a fixed tone list in the contract. A quotation that mentions customers is refused as misplaced targeting.

**Discount** — Any value above 0% up to 100%, with at most two decimal places, held as integer basis points and written in JSON as a percentage (`12.5`). The earlier 1–90 whole-number limit had no basis in the case. More decimals are refused, never rounded. A minus sign anywhere on the percentage is refused, and so is a dash that could be one.

**Window** — 1 to 365 days is an MVP product choice, not a case requirement. It also keeps the duration far from overflow.

## D3 · Audience and personalization · R03, R05–R08

For the cart example, freeze preview time T in UTC. Include both ends of [T − 720 hours, T]. Require a non-empty cart and no purchase at or after the latest addition through T. Prior purchasers and people with no purchases can qualify. Show this interpretation, including the non-empty-cart condition, in the preview. It narrows the example audience and must never apply to unrelated campaigns.

Use a separate greeting field for `{{first_name}}`. Keep the SMS and email bodies and email subject free of placeholders. Render names literally, escape HTML and never expand inserted text again. Whitespace-only names count as missing. Use Unicode code points after rendering, rather than byte counts or carrier billing units. Show the two variants with counts per channel. Use neutral copy for a missing or overflowing name. Block invalid neutral copy. Rejecting an entire campaign for an outlier or sizing all content to its longest name would penalize everyone.

Edits invalidate the preview. At approval recheck current audience membership, names, consent and assignments against the reviewed snapshot, including intervening purchases. Require review if anything relevant changed. Freeze recipients and rendered messages together. For queued cart reminders suppress new sends after purchase or an empty or unverifiable cart. Recheck consent before every attempt. An in-flight request cannot be recalled. Resolve ambiguous earlier attempts under D6.

**Check** — Use the six-row PLAN fixture, exact time boundaries and a 5,000-person cohort with one overflowing name. Test a missing name, literal braces, a stale approval and a purchase between two channel attempts. A changed name after approval cannot mutate an approved payload.

**Result, audience only** — One fixed parameterized query serves every rule, so there is no SQL builder. Exact IDs pass for the acceptance example, both sides of the 720-hour boundary at microsecond precision, cart states, purchase order and consent. The schema keeps only the latest purchase, so a purchase recorded after T also excludes a customer.

**Result, personalization** — One greeting with `{{first_name}}` and one without serve both channels. Only the neutral version can block a draft, because every name that does not fit falls back to it. 4,999 named and one neutral SMS pass as a unit test. The counts come from the recipient snapshot and respect consent per channel. The browser renders a live preview with an example name, never a customer's.

**Offer in copy** — Every percentage must equal the validated one, and both bodies must state it. A dash between spaces counts as punctuation here, unlike in a brief. Amounts of money, "up to" and percentages in words are refused. A short list again: it reduces risk and does not replace the review.

**Time** — The API reads the real UTC clock once per preview. Seed times are relative to first insertion, and tests pass a fixed T. A configurable API clock would keep old demo data matching but could hide real time from consent and purchase checks later. A kept demo database therefore ages out of the window.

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
