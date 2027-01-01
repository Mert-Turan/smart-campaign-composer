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

**Result, first call only** — The model returns three allowlisted conditions and an offer, or a rejection. Go reads city, days and percentage from the brief itself and requires equality, which stops a broadened window or wrong discount. The alternative, trusting any in-range value, would accept 20% for a 30% brief. The cost is that these values must be written explicitly. The mock shares the text reader, so agreement in mock mode proves little. Stubbed wrong outputs test the check. 80 of 80 mock evaluation briefs pass in `make eval`.

**Result, second call** — An eligible preview stores the campaign: brief, validated rule and offer, and a snapshot of its recipients. The browser gets an ID and later sends nothing but that ID and text, so targeting runs once and no client-supplied offer or count is trusted. Alternatives: a signed token avoids the tables but approval needs them anyway, and extracting the segment again costs a call and may give another audience. The cost is a write per eligible preview, with no cleanup yet.

**Revisions** — Every valid draft or edit is an immutable row numbered per campaign. Writing requires the latest number, so a late draft cannot replace an edit and approval can name exactly what was reviewed. Invalid content is never stored.

**What the model sees** — Language, percentage and the quoted preferences. Not the raw brief, which leaves less room for injected instructions but also gives a live model less context. Revisit this with real trials.

**Streaming** — The model streams the JSON contract itself, and Go reads field text out of the unfinished document. An adapter for a real model therefore only forwards bytes. Text stays provisional until the complete document passes the strict decoder and the same checks as an edit. The browser reads the stream with `fetch`: `EventSource` cannot POST and reconnects by itself, which would start another generation. A new generation cancels the previous one for that campaign, so a retry never waits for an abandoned request. That registry is per API process. Across processes the revision number still protects the result.

**Claude adapter** — The official Go SDK, used by the same two interfaces as the mock. It returns raw JSON, and everything after that is shared. The alternative, plain HTTP, avoids 16 indirect modules but means writing the event stream and retry rules ourselves. A key selects it, and there is no fallback to the mock: made-up drafts must not look like Claude's. The SDK's automatic search for credentials and settings is switched off, so only the documented variables decide where a brief goes. Structured outputs enforce the shape, Go still checks it. The SDK repeats a request that was refused at the start up to twice, so one model call can be three HTTP requests. Only `end_turn` counts as an answer, so cut off, refused and schema-violating ones are discarded. Logs contain status, error type and request ID, never the brief or the key. A refused start with a `Retry-After` above five seconds is not repeated: the SDK would sleep through it, and the marketer would see a timeout instead of "busy". The API's optional fallback to another Claude model after a refusal is not used: it is a beta feature, and the page would not show that another model wrote the text.

**One bug the fake API caught** — The schema first asked for `null` in the unused half of the answer. Our decoder refuses nulls, so every live brief would have failed. The schema now has two alternative forms. Tests send complete fake API responses through the adapter, the validation and the database. They cannot show that the real API accepts the schemas or that Claude reads briefs well.

**Kinds of failure** — Every model failure used to read "did not respond", also a wrong key or a refusal. The page now tells apart what somebody can do about it: try again, wait, rephrase, or fix the server settings. The exact API error stays in the log.

**Order of the drafts** — Claude writes required fields in the order of the schema, and Go sorts the keys of a map. The email body would have streamed before the greeting. The schemas keep their own order now. This follows the documentation and was not seen live.

**Evaluation** — Three layers, because they answer different questions. Hand-written briefs and copy rules run through the application with the mock. The same briefs run through the Claude adapter against a local server that answers like the mock, and 38 scripted answers, mostly wrong, show what the validation stops. A live run is a separate command that needs a key and a confirmation, and no test container has a way to the internet. One score for everything was rejected: a deterministic mock always reaches 100% on patterns it was built for, which says nothing about Claude. Rules that the copy check misses are listed as gaps instead of left out.

**Semantic checks** — Equal values are not enough: a model can return the standard rule for customers who did purchase. The backend therefore asks a few questions of the brief itself. Is a cart mentioned? Is the purchase negated? Does each window sit with the cart addition rather than the purchase? Is the city excluded? Is there a number nobody explained, or a listed unsupported criterion? A failure returns 422 before any query. Alternatives: a second model call adds cost and can repeat the same mistake, model-quoted evidence enlarges the contract and still trusts the model, and reusing the mock's closed vocabulary would block most natural wording. The word lists in `semantics.go` are deliberately short, so unlisted criteria pass and some harmless wording is blocked. The checks reduce risk and do not guarantee understanding.

**Channels** — Campaigns always use SMS and email. This is an MVP product choice, not a case requirement. If a brief names a channel, every channel name must belong to an un-negated "SMS and email" pair, otherwise the backend returns 422 whatever the model says. The alternative, a list of restrictive words such as "only", would miss any phrasing not on the list. The cost is that harmless mentions of one channel are refused too.

**Cart activity** — A cart mention next to an explicit other activity, such as viewing, emptying or removing, is refused. No specific addition verb is required, so "left items in their cart" still passes, as would an unlisted activity.

**Strict JSON** — Model output and requests reject duplicate keys, differently cased keys, nulls and invalid UTF-8. The standard decoder accepts all four.

**Content preferences** — The model returns tone and length wishes as quotations, and Go accepts only text found in the brief. Quotations avoid a fixed tone list in the contract. A quotation that mentions customers is refused as misplaced targeting.

**Discount** — Any value above 0% up to 100%, with at most two decimal places, held as integer basis points and written in JSON as a percentage (`12.5`). The earlier 1–90 whole-number limit had no basis in the case. More decimals are refused, never rounded. A minus sign anywhere on the percentage is refused, and so is a dash that could be one.

**Window** — 1 to 365 days is an MVP product choice, not a case requirement. It also keeps the duration far from overflow.

**Addresses** — Each step has an address, handled with the browser's History API in two small files. A router library would add a dependency for five addresses and would not know our rules: an address may only load, an approved campaign always leads to delivery, and unsaved edits are protected. Entries are numbered, so a refused Back can be undone in the right direction.

**A lost approval answer** — A timeout or 502 does not say whether the campaign was approved. The page reads the campaign up to three times within four seconds and then shows what is stored, or that it could not find out. Approving again is always safe.

**Leaving during an approval** — The first version cancelled the request when the marketer went back, and then showed "Nothing is sent until you approve" although the campaign was already being sent. A question before leaving was the obvious fix, but browsers can skip it, and it does not help after a reload. So an approval now belongs to the tab and not to the view: it continues, a notice shows its result on every page, and it is written to `sessionStorage` before the request leaves. After a reload the page only looks the result up. A second approval of the same campaign is not sent while the first is open. Storing approvals on the server as pending would add a state that the transaction does not need.

## D3 · Audience and personalization · R03, R05–R08

For the cart example, freeze preview time T in UTC. Include both ends of [T − 720 hours, T]. Require a non-empty cart and no purchase at or after the latest addition through T. Prior purchasers and people with no purchases can qualify. Show this interpretation, including the non-empty-cart condition, in the preview. It narrows the example audience and must never apply to unrelated campaigns.

Use a separate greeting field for `{{first_name}}`. Keep the SMS and email bodies and email subject free of placeholders. Render names literally, escape HTML and never expand inserted text again. Whitespace-only names count as missing. Use Unicode code points after rendering, rather than byte counts or carrier billing units. Show the two variants with counts per channel. Use neutral copy for a missing or overflowing name. Block invalid neutral copy. Rejecting an entire campaign for an outlier or sizing all content to its longest name would penalize everyone.

Edits invalidate the preview. At approval recheck current audience membership, names, consent and assignments against the reviewed snapshot, including intervening purchases. Require review if anything relevant changed. Freeze recipients and rendered messages together. For queued cart reminders suppress new sends after purchase or an empty or unverifiable cart. Recheck consent before every attempt. An in-flight request cannot be recalled. Resolve ambiguous earlier attempts under D6.

**Check** — Use the six-row PLAN fixture, exact time boundaries and a 5,000-person cohort with one overflowing name. Test a missing name, literal braces, a stale approval and a purchase between two channel attempts. A changed name after approval cannot mutate an approved payload.

**Result, audience only** — One fixed parameterized query serves every rule, so there is no SQL builder. Exact IDs pass for the acceptance example, both sides of the 720-hour boundary at microsecond precision, cart states, purchase order and consent. The schema keeps only the latest purchase, so a purchase recorded after T also excludes a customer.

**Result, personalization** — One greeting with `{{first_name}}` and one without serve both channels. Only the neutral version can block a draft, because every name that does not fit falls back to it. 4,999 named and one neutral SMS pass as a unit test. The counts come from the recipient snapshot and respect consent per channel. The browser renders a live preview with an example name, never a customer's.

**Name token** — A marketer replaced `{{first_name}}` with a real name, and the backend refused it. The editor now shows the name as a fixed token between two ordinary text fields and puts the placeholder back itself, so the contract is unchanged and the mistake is impossible. A rich text editor would add a dependency for one token. An on/off switch was considered and left out: it would add a third kind of draft to validate and approve, and the greeting without a name already covers people without one.

**Same text everywhere** — The preview trimmed text the backend sends, and ignored the email limit. Nothing is trimmed now, and `render.ts` and `Content.SMS` / `Content.Email` run the same 14 cases from `render.json`. `make test` fails if the two copies of that file differ. Approval stores the backend's text.

**Snapshot** — The audience query now reads names together with consent and cart in one statement, and the snapshot is written from those rows. Before, names were read a second time, so a deletion or rename in between made the stored audience differ from the counted one. One statement needs no stronger isolation level.

**Freshness at approval** — Every reviewed person is compared with current data: city, window, cart, purchases, consent on the reviewed channels and name. Any difference refuses the approval with counts per kind, and the marketer refreshes and reviews again. A purchase after T disqualifies even if the cart was refilled. People and channels that became eligible are ignored: they were not reviewed, so they get nothing, and in a live shop they would block every approval. A refresh replaces the snapshot and increases `audience_version`, which approval must name. A new campaign per refresh was rejected, because the old one could then be approved as well.

**How long the window stands** — For 15 minutes after the count the window stays at the preview's T. After that, approval moves it to now, so a tab left open for days cannot reach people who left the window long ago. Checking against now every time looks stricter but fails in practice: if 5,000 people are spread over a 7-day window, one leaves about every two minutes, and every review could already be outdated. A flat expiry would send the marketer back even if nobody changed. The review shows the time of the count. The 15 minutes are a product choice.

**Offer in copy** — Every percentage must equal the validated one, and both bodies must state it. A dash between spaces counts as punctuation here, unlike in a brief. Amounts of money, "up to", percentages in words and a few gifts and deadlines are refused. A short list again: it reduces risk and does not replace the review.

**Demo customers** — 4,994 people are generated in Go from their ID, so every database gets the same ones. SQL with `random()` would differ each time, and a file of 5,000 rows is hard to review. A new migration was not needed: they are data, and an applied migration must never depend on the date. A marker in `schema_migrations` makes sure they are added once, in one transaction. `ON CONFLICT DO NOTHING` alone would bring deleted customers back on every start. Tests with exact counts keep the six fixtures alone.

**Size** — With 5,000 customers the audience query reads the whole table in about 1 ms, so an index would only add work. The largest possible campaign, 10,000 deliveries, is approved in about half a second.

**Time** — The API reads the real UTC clock once per preview. Seed times are relative to first insertion, and tests pass a fixed T. A configurable API clock would keep old demo data matching but could hide real time from consent and purchase checks later. A kept demo database therefore ages out of the window.

## D4 · Durable PostgreSQL jobs · R08–R11

Transition the reviewed revision to approved and insert jobs in one transaction. Enforce uniqueness on campaign, recipient and channel. A repeated approval returns the existing outcome. This avoids a separate broker and the failure gap between approval and enqueue.

Claim due work with FOR UPDATE SKIP LOCKED and a short transaction. Store an expiring lease and a fresh ownership token. Keep the HTTP timeout shorter than the lease with margin. Recheck ownership before sending. Guard completion by token and expiry so a late worker cannot overwrite a newer result. Never hold a database transaction over HTTP. Reclaim expired work and reconcile any attempt that may have left the process. Lease expiry alone cannot prevent external duplicates.

**Check** — Race two approvals and workers. Kill one after acceptance, restart the provider, reclaim the lease and attempt a stale completion. Expect one durable provider acceptance per key.

**Result, state** — A campaign has an approval or not. Everything after that is counted from its deliveries, so a stored status cannot contradict them.

**Result, approval** — One transaction locks the campaign row, then reads. It checks the revision, the audience version, the content and the snapshot, inserts every delivery with its final text and sets the approval. Every revision is written by a statement that takes the same lock and requires `approved_at IS NULL`. So whoever comes second sees the first: a waiting edit or late generation is refused, and a waiting approval finds the newer revision and is refused. Twelve concurrent approvals create one set of jobs. An error in the middle leaves a draft. Customers are not locked: a change after the comparison is caught by the worker.

**Result, unseen revisions** — Cancelling cannot recall a draft the server is already storing. The page therefore reads the campaign after a cancellation, a lost connection or a 409 and shows an unseen revision as a decision: use it, or keep your own text and save over it deliberately. That read can still be too early. This is harmless, because saving and approving name the revision they are based on and the backend refuses an old one.

**Result, queue** — A claim sets a new token and moves `available_at` 30 seconds ahead. That one column is both lease end and retry time, so one partial index serves the queue and abandoned work needs no cleanup job. Results are recorded only with the current token. A result that arrives after expiry but before another claim is kept, because it is still true. In a manual run with 2,400 deliveries, killing one of two workers and the provider left one acceptance per delivery.

**Restart after a crash** — Long-running services use `restart: on-failure`. `always` would bring back what somebody stopped. `migrate` has no policy, because repeating a failed migration hides the error, and the test project disables restarts so that a crash fails the run.

## D5 · Pace dispatch in PostgreSQL and verify rolling windows · R09, R11

The ceiling is 100 attempts per channel in every half-open second [t, t + 1s), across campaigns, workers and retries. Slots are 12.5 ms apart, which allows 80 per second. The rest is a reserve for requests that are held up and then arrive together.

Keep one next-eligible timestamp per channel. In a short transaction lock that row, read clock_timestamp() after acquiring the lock and take a slot only when due. Advance from current time, never from an overdue timestamp. Never build up catch-up credits or reserve future slots. Fail closed when coordination is unavailable.

A sliding-window log permits bursts and requires atomic count-and-insert plus cleanup. A per-worker limiter multiplies capacity. Redis would add another service without fixing a pause between a grant and HTTP. Pacing simplifies coordination but lock contention may reduce throughput. A worker can still stall after its final check, and network jitter can bunch arrivals.

**Check** — Record grant, HTTP start and provider receipt times separately. With two workers, multiple campaigns, both channels and retries, pause a worker after its grant and inject network jitter. Sort each channel's timestamps independently per measurement point. Any 101 consecutive events spanning less than one second violate that window. Report the peak, throughput and lock waits. Treat any overshoot as a failed test. Revisit dispatch coordination or reduce the target and rerun before claiming compliance. A passing run is evidence for that workload only.

[PostgreSQL row locking](https://www.postgresql.org/docs/current/sql-select.html#SQL-FOR-UPDATE-SHARE) · [PostgreSQL time functions](https://www.postgresql.org/docs/current/functions-datetime.html#FUNCTIONS-DATETIME-CURRENT)

**First version and what was wrong** — It allowed 90 per second, took the permit and made the final check in two steps, and let each worker open four requests. An earlier note here said that this "bounds a bunch after a pause" and reported peaks of 71 to 80. That covered two workers on a healthy network only. The limit grew with every worker: six workers and a provider that stalled for 400 ms produced 106 arrivals in one second, and three workers after a 21-second stall 134.

**Result** — Two changes. First, slot, final check and attempt mark are one transaction, so no permit exists that a paused worker could use later. What remains is the gap between commit and HTTP start. A slot older than 100 ms is given back and nothing is sent. Second, at most 10 requests per channel are open over all workers, counted in the same transaction. Ten held requests plus 81 slots in a second stay below 100 with any number of workers.

`make measure` counts slots, HTTP starts and arrivals separately, for both channels at once. The table shows the highest value of either channel in one complete run with 1, 3, 5 and 6 workers each. The limit is 100. Every run ended with one acceptance per delivery, no duplicate and no unexpected answer.

| Highest count in any second | Slots | HTTP starts | Arrivals | Retry POSTs per run |
| --- | --- | --- | --- | --- |
| Steady, two campaigns | 73 | 73 | 73 | 0 |
| 100 ms before the provider processes | 73 | 74 | 74 | 0 |
| 100 ms between acceptance and answer | 74 | 74 | 74 | 0 |
| Accepted, but every fifth answer is a 500 | 73 | 74 | 74 | 0, a lookup finds the message |
| Every fifth message refused once with a 500 | 74 | 74 | 74 | 161 |
| 400 ms stall every 1.5 s | 73 | 73 | 82 | 0 |
| 21 s stall, longer than the HTTP timeout | 74 | 75 | 75 | 16 to 18 |
| 60 s stall | 75 | 76 | 85 | 4 to 14 |

Earlier runs of the 60 s stall reached 80 and 83 arrivals. `make test` repeats six short versions with three workers and applies the same checks. Real throughput is about 72 per second, because taking the lock adds to the 12.5 ms.

**The price** — With 10 open requests, a channel sends at most 10 per response time: 80 per second up to 125 ms, 40 at 250 ms, 10 at one second. More workers do not change that. They only add resilience. Before, they added throughput and broke the limit. A longer queue was preferred, because the limit is a requirement and speed is not.

**The first measurement was wrong** — Two scenarios did not test what their names said. The 100 ms hook passed each request to the provider twice. The body was used up by then, so the worker got a 422 and all 808 deliveries per run ended as failed, while a special case skipped the check that would have shown it. "Every fifth request fails and is retried" accepted the message before the 500, so a lookup resolved it and no retry was ever sent. Now every scenario must end with one acceptance per delivery and state the answers and requests it expects, no scenario has its own exceptions for that, and requests are counted by key whatever became of them. A test hook that passes a request on twice fails the test.

**Failure rate** — Every fifth message is refused once with a 500, by count. Three bad answers in a row would pause the channel and lower the rate, which would make the measurement easier. The worker keeps its own settings in `make measure`, so a retry comes at least 10 seconds after the refusal. The second campaign falls due in that time, because retries queue behind work that was due earlier. `make test` uses shorter waits.

**What this does not prove** — Arrival cannot be guaranteed by a sender. A request that timed out here may still be on its way, and during a long stall about one more per minute joins it. All measurements ran on one machine. A worker that is frozen between the 100 ms check and the system call can send late. That is at most the 10 open requests.

## D6 · Resolve uncertain outcomes by delivery key · R08–R12

Persist a stable key and immutable payload per logical delivery. The mock provider durably records acceptance before responding, rejects reuse with different content and returns the original result on identical retries. Expose read-only status by key. An acceptance means the provider accepted the job, not that a handset received it.

| Situation | Action |
| --- | --- |
| Refused as invalid: 400, 413, 415, 422 | Final. Failed, unless an earlier attempt is unresolved. |
| Not taken: 429, 401, 403, 404, no connection | Pause the channel. Costs the delivery nothing. Honor Retry-After on 429 and 5xx, in seconds or HTTP-date form. |
| Unclear: timeout, lost response, 5xx, crash after dispatch | Look up the key first. Record an existing acceptance. If still eligible and within the budget, repeat with the same key and payload. |
| 409, other content under this key | Final and unknown. Repeating cannot help, and nobody can say what the customer got. |
| Consent withdrawn or cart disqualified | Stop new sends. Skipped only if no earlier attempt could have succeeded. Otherwise only lookups. |
| Budget used up | Failed only for a definite failure. Unresolved outcomes stay unknown. |

A missing key during an in-flight request does not establish rejection. Without provider-side deduplication, retrying an ambiguous attempt can duplicate a message. Without lookup, the final state may remain unknown. Include unknown in dashboard totals and metrics without personal labels.

**Check** — Accept and drop the response, then revoke consent before retry. Expect no additional send, an accepted result if lookup confirms it, and unknown if lookup is inconclusive. Also verify a worker crash, a permanent rejection and both Retry-After formats.

**Result** — The delivery ID is the key. Just before a request, one transaction takes the slot, checks lease, consent and cart, and marks the delivery as uncertain. Only a definite answer clears the mark. A worker that finds it, after a timeout or a crash, first asks the provider by key. If the message was accepted, that is recorded, even if consent was withdrawn since. If not, the same request may be sent again only when the customer still qualifies. Otherwise the lookup repeats and the result finally becomes unknown (see below). The provider stores the acceptance under a primary key before it answers, so even a wrong decision here could not produce a second acceptance.

**Retries belong to the channel first** — The first version gave every delivery five attempts within about 30 seconds. An outage of one minute therefore failed a whole campaign for good. Now an outage pauses the channel in PostgreSQL, for all workers, and one request at a time tests whether it is over. SMS and email are independent. `attempts` counts every request, `retries_used` only unclear answers, because then this message may be the cause. That budget is 10, about five minutes. Authentication and address errors count as outages: somebody repairs them, and failing thousands of messages for a wrong key would be worse. After 24 hours without success a delivery expires, because a cart reminder is worthless by then. A broker with delayed queues would add a service and still need this logic.

**Retry-After** — Seconds and all HTTP-date forms. A date is compared with the provider's own `Date` header, so a wrong clock on either side does not matter. Unusable, negative and past values fall back to the doubling pause, which has up to 25% jitter. It is honored in full. The first version cut it to one hour and then sent requests the provider had asked not to get. Now only values above 30 days are cut and logged as a mistake, because an error such as milliseconds instead of seconds should not silence a channel for years. A cooldown can outlast the 24 hours a delivery has. Such deliveries end as `failed` during the pause instead of after it, and uncertain ones are still looked up. Any 5xx may carry the header, as gateways send it with 502 and 504 too. The pause and every slot lock the same row. So no slot is taken between the moment a pause is stored and its end. Requests that are already open, and one whose slot was taken just before, at most 100 ms earlier, can still leave (`TestNoSlotAfterACooldownBegan`).

**Not found is weak evidence** — The first version accepted the first "not found" and gave up on lookups after two minutes, measured from the attempt. A worker that was down for longer than that turned its open deliveries into unknown after a single failed lookup. Now "not found" allows a repeat only 10 seconds after the request. A lookup without an answer proves nothing: it needs 24 hours and 10 failures before the result is called unknown. If the provider answers "not found" and sending is no longer allowed, two minutes are enough.

**Simulation** — The mock provider follows scripted rules by count, never at random, so tests and demonstrations repeat exactly. The endpoint exists only with `PROVIDER_SIMULATION=on`. The provider stores a request on arrival, before it processes it, so refused and abandoned requests count too. Before, it recorded only those it accepted, repeated or found in conflict, although migration 4 claimed all.

**Go repeats requests** — `net/http` resends a POST by itself after a broken connection if it carries an `Idempotency-Key`. That attempt would skip the consent check and the rate limit, so the client makes the body non-repeatable. A test counts the requests.

**The provider's data** — It lives in its own schema of the same PostgreSQL server, which saves a second database in the demo. Nothing but convention stops the worker from reading it. A real provider would be out of reach.

**Final check** — Consent is read in the transaction that takes the slot and marks the attempt. A withdrawal committed later, typically within a few milliseconds before the provider receives the request, comes too late.

**Order** — Due work is sent oldest first, so a retry waits behind everything that fell due before it. Priorities for retries would let one bad message overtake a whole campaign. Lookups are not rate limited, because they are not messages. At most 10 run at once per worker and channel.

## D7 · Metrics from two sources · R12

Prometheus text on `/metrics`, with the official Go client. Writing the format by hand saves the dependency but not the histograms. There is no metrics server in Compose: `curl` is enough to inspect them, and the page already shows live progress. A Grafana dashboard would add two services and no evidence, so it was left out.

What is stored is read from PostgreSQL, and only what is not stored is counted in the process. Counting everything in the process would be simpler, but a restart would reset "accepted" while the campaign goes on, and two workers would each know a part. Counting everything from the database would need a log of every answer. A delivery is one row with one status, so retries cannot count it twice. If the database does not answer, those metrics are missing rather than zero.

Labels have a fixed set of values. Campaign IDs are only in the log, because a label per campaign would grow forever. One test runs a campaign with a 429, a 422, a 500, a lost answer, a withdrawal and a dead worker, and compares every number with the deliveries and with the requests the provider stored. It also fails if a label or value looks like personal data.

**Stored attempts can exceed requests** — An attempt is recorded before its request leaves. After killing a worker during a campaign of 776 deliveries, the database had 772 attempts and the provider 771 requests. The extra one is deliberate: the other order could send a message nobody knows about.
