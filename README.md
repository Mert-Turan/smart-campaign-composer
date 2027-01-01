# Smart Campaign Composer

A marketer describes a campaign, reviews the audience and drafts, approves once and follows delivery. Only synthetic customers and a mock provider are used.

**Current state:** a brief becomes a validated audience preview, then streamed SMS and email drafts that can be edited and saved. The marketer reviews and approves one version, and a worker sends it to a mock provider while the page shows the stored results. A mock model writes the drafts unless an API key is configured.

> The Anthropic Claude adapter is implemented and tested against a local simulated Anthropic API. No live Anthropic API calls were made during development verification. The default application and automated evaluation suite run without API credentials. Reported deterministic evaluation results do not measure the quality of the live Claude model.

## Run

Requires Docker with Compose 2.24.4 or later. No `.env` file, API key or local runtime is needed.

```sh
docker compose up --build
```

Open <http://localhost:8088>. If that port is taken, copy `.env.example` to `.env` and change `WEB_PORT`.

`docker compose down` stops the stack and keeps its data. Adding `-v` also deletes the database volume.

Write a brief or choose **Use example brief**, then **Analyze audience**. The page shows who matches, how many messages each channel would carry and the rules the backend applied. **Edit brief** returns to the text and discards the preview, so a changed brief always needs a new analysis.

**Continue to content** streams the drafts. They are read-only while they are written and are kept only when the complete draft passes validation. Then edit them, switch the preview between the versions with and without a name, try another example name and **Save changes**. Going back to the audience keeps the drafts. Editing the brief discards them, and asks first if you changed them. The first name is a fixed token in the greeting, so typing around it cannot break it.

**Continue to review** shows the saved version, both variants with their customer counts, the audience and the rules. **Approve & send** creates the deliveries, and the page follows them. Every step has its own address: `/campaigns/<id>/audience`, `/content`, `/review` and `/delivery`. Back, Forward, reload and direct links work, and `/campaigns/<id>` opens the step where work continues. An address only shows what is stored. It never creates, generates or approves anything. An approved campaign always opens in delivery. Unsaved edits stay while you move within a campaign, and the page asks before it drops them.

An approval cannot be taken back, so leaving the page does not cancel it. While its answer is missing, Back leads to the review again, and any other page shows a notice with the result as soon as it is known. After a reload or a lost answer the page looks up what was stored. It never repeats the approval by itself, and it says "nothing was sent" only after a definite refusal. The header says "Mock mode" or "Live model".

### Demo data

A new database gets 5,000 synthetic customers: six fixtures for exact checks and 4,994 generated ones. The same customers come out every time, with timestamps relative to the moment of seeding. They include Turkish and international names, missing and very long names, every combination of consents, empty and unknown carts, and purchases before and after the cart addition. 5% live in cities that cannot be targeted.

| Brief | People | SMS | Email | Messages |
| --- | --- | --- | --- | --- |
| The example: Istanbul, 30 days | 555 | 371 | 406 | 777 |
| Istanbul, 365 days | 887 | 584 | 649 | 1,233 |
| Izmir, 30 days | 209 | 157 | 146 | 303 |
| Bursa, 60 days | 186 | 120 | 136 | 256 |
| Ankara, 7 days | 113 | 74 | 88 | 162 |

These are the numbers right after seeding. They shrink as the data ages. Of the 371 SMS in the example, 344 have a name, 23 have none and 4 have a name that is too long. Sending the example takes about six seconds.

Customers are added once per database. A later start changes nothing, also not consents or deleted customers, and existing campaigns keep their stored audience. A database from an earlier version gets them on the next start. `SEED_CUSTOMERS=off` leaves only the six fixtures in a new database.

### Use Claude (optional)

Put `ANTHROPIC_API_KEY` in `.env` or the environment and start the stack again. Both model calls then go to the Claude API, which receives the brief and is billed to the key's owner. A key that is already exported in your shell counts too. `ANTHROPIC_MODEL` replaces the default `claude-opus-5-6`, which requires 30-day data retention. Without a key nothing leaves your machine. Only the `api` container gets the key.

| | Mock, the default | Claude |
| --- | --- | --- |
| Understands | The patterns listed below | Free wording, within the same one audience rule |
| Writes | Fixed copy by language, tone and length | New copy each time |
| Network and cost | None | Each step is one call, up to three HTTP requests if the API refuses the start |
| Same brief, same result | Always | Not guaranteed |

The default model and newer ones such as `claude-sonnet-5-6` and `claude-haiku-5-5` support every setting the adapter uses. Haiku 4.5 and Sonnet 4.5 do not and would refuse every request.

Claude's answers pass the same validation as the mock's. If a live call fails, the page says what kind of failure it was: busy, declined, no answer or wrong server settings. It never falls back to the mock. Claude gets the brief for the first call, then only the language, discount and style wishes for the second. It never gets customers, names or counts and has no tools.

## Test

```sh
make test
```

This builds a separate `smart-campaign-test` project with an in-memory database and no published ports, runs the checks in containers, removes the project and exits non-zero on failure.

| Command | Runs |
| --- | --- |
| `make test` | Go vet, unit, PostgreSQL, evaluation and stack tests, plus the frontend unit tests |
| `make eval` | The evaluation alone, with a summary. Under a minute after the first build. |
| `make test-browser` | The page in Chromium: addresses, reload, leaving during an approval, unsaved edits, lost answers, lost progress, accessibility, phone width. Not part of `make test` because its image adds about 450 MB. |
| `make measure` | Send rates with 1 to 6 workers, normal, with slow or failing answers and with stalls. About five minutes. |

All four use the same isolated project without a way to the internet, so run one at a time. Without Make, for example on Windows, run these in order. The third command's exit code is the test result. The last command must succeed too.

```sh
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml build
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml run --rm test
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
```

GitHub Actions runs `make test` and `make test-browser` on pull requests and pushes to `main` ([workflow](.github/workflows/ci.yml)). It needs no keys or `.env` file. A new runner has no build cache, so the frontend tests always run there. Locally Docker may reuse them for unchanged files: `docker build --no-cache-filter=build ./web` forces a run.

## Audience preview

```sh
curl -i http://localhost:8088/api/audience/preview \
  -H 'Content-Type: application/json' \
  -d '{"brief":"Send a friendly 30% discount reminder to Istanbul customers who added an item to their cart in the last 30 days and did not purchase."}'
```

The response holds the interpreted conditions, the offer, counts and any tone or length wishes quoted from the brief in `content_preferences`. It never contains customer records. Preferences do not affect the audience and set the tone of the drafts. `status` is `eligible`, `no_matches` or `no_consent` (people match, but no channel is allowed). An eligible preview is stored as a campaign with its recipients, and the response carries its `campaign_id`. Other previews are not stored.

| HTTP status | Meaning |
| --- | --- |
| 200 | Valid brief, including an empty audience |
| 400, 413 | Malformed or oversized request |
| 422 | The brief needs a revision: `ambiguous_targeting`, `unsupported_criteria` or `invalid_discount` |
| 502 | `model_unavailable` (no complete answer within 45 seconds), `model_declined`, `model_misconfigured` (key, billing or model name) or `invalid_model_output` (broke the contract or contradicted the brief) |
| 503 | `model_busy` or a failed audience query |

### Supported mock briefs

The mock is a pattern matcher, not a language model. Every brief needs all of these, in Turkish or English:

| Part | Examples |
| --- | --- |
| One city: Istanbul, Ankara, Izmir, Bursa or Antalya | `İstanbul'daki kullanıcılara`, `customers in Ankara` |
| Cart addition with its window, 1 to 365 days | `son 30 günde sepetine ürün ekleyip`, `son 2 hafta içinde sepete ürün ekleyen`, `added an item to their cart in the last 7 days` |
| No purchase | `alışveriş yapmayan`, `satın almayan`, `sipariş vermeyen`, `did not purchase`, `didn't buy` |
| One discount above 0% and at most 100%, with up to two decimal places | `%30 indirim`, `yüzde 12,5 indirim`, `7.99% off` |
| Optional channels, only both together | `SMS ve email gönder`, `Hem SMS hem e-posta gönder`, `SMS ve email üzerinden`, `Send both SMS and email`, `via SMS and email` |
| Optional tone or length, tied to the message | `Mesaj enerjik olsun.`, `Samimi ama kısa olsun.`, `Keep it playful.`, `a short, friendly reminder` |

The 365-day limit is our MVP scope choice, not a case requirement. So is sending every campaign through both SMS and email: leaving channels out and asking for both give the same audience, and consent is always checked per channel. A request for one channel, such as `Sadece SMS gönder` or `Do not send emails`, returns 422 with `criterion: channel`.

Tone words are `samimi`, `kısa`, `sıcak`, `resmi`, `net`, `sade`, `eğlenceli`, `enerjik`, `neşeli`, `esprili`, `profesyonel`, `short`, `brief`, `concise`, `friendly`, `warm`, `formal`, `casual`, `clear`, `simple`, `fun`, `playful`, `energetic` and `professional`. They count only when they describe the message. `Enerjik müşterilere gönder` is rejected as a customer criterion.

A small set of neutral words such as `gönder` and `customers` is also accepted. Any other word is rejected and quoted back, so an unsupported condition is never ignored. The word lists are in [`backend/internal/llm/mock.go`](backend/internal/llm/mock.go).

### Evaluation

`make eval` needs no key and no network. All expected results are written by hand in [`testdata`](backend/smoke/testdata).

| Layer | Scenarios | Result |
| --- | --- | --- |
| Application with the mock: 80 briefs in Turkish and English with exact customers, counts or refusals, and 8 complete drafts | 88 | 88 as expected |
| Copy rules: offer, misleading claims, limits, placeholders and names | 33 | 33 as expected, plus 3 known gaps |
| Claude adapter, simulated API that answers like the mock | 88 | 88 as expected |
| Claude adapter, simulated API with good and faulty answers: wrong values, SQL, broken or cut off JSON, refusals, 401, 402, 429, 500, 529, timeouts | 38 | 38 as expected |

This shows that the contracts hold and that a wrong answer is stopped. It says nothing about how well Claude understands briefs or writes. The mock was built for these patterns, so its perfect score is expected. The gaps are an invented stock level, an invented condition and an offer in other words: the copy check does not notice them.

`make eval-live LIVE_EVAL=spend-credits` sends the same briefs to the real API and prints how many were understood, with the drafts for a person to judge. It costs money, needs `ANTHROPIC_API_KEY` exported in the shell and is never started by anything else. **It has not been run.** Only its harness was tested, with the simulated API.

## Content drafts

```sh
ID=<campaign_id from a preview>
curl -N -X POST http://localhost:8088/api/campaigns/$ID/content
```

The response is a stream of Server-Sent Events. Errors before it starts are ordinary JSON.

| Event | Data | Meaning |
| --- | --- | --- |
| `delta` | `{"field","text"}` | Provisional text to append to one field |
| `complete` | `{"revision","content","assignments"}` | The whole draft is valid and stored |
| `error` | `{"code","message"}` | Nothing was stored |

A stream that ends without `complete` or `error` was interrupted, and the server may still have stored the draft. `GET /api/campaigns/{id}` tells. The page asks after a cancellation or lost connection and offers such a draft instead of claiming that it was discarded. The fields are `greeting`, `neutral_greeting`, `sms_body`, `email_subject` and `email_body`. `assignments` counts, per channel, who would get the version with a name and who gets the neutral one because the name is missing or too long.

`POST /api/campaigns/{id}/revisions` with `{"base_revision", "content"}` validates an edit and stores it as the next revision. It returns 422 with the affected fields, 409 `content_changed` if a newer revision exists, or 409 `campaign_approved`. The page then shows the newer revision and asks which one to keep. Both paths apply the same checks:

- `{{first_name}}` appears exactly once in `greeting` and nowhere else.
- The SMS with the neutral greeting has at most 160 Unicode code points, and the subject at most 80. Nothing is shortened automatically.
- Every percentage equals the validated offer, and both bodies mention it. Limits such as "up to", amounts of money, and a short list of gifts and deadlines such as "free shipping" or "today only" are refused.

The mock chooses fixed copy by language, tone and requested length. `MOCK_STREAM_DELAY` sets the pause between its chunks.

## Review, approval and delivery

```sh
curl http://localhost:8088/api/campaigns/$ID
curl -X POST http://localhost:8088/api/campaigns/$ID/approval \
  -H 'Content-Type: application/json' -d '{"revision":1,"audience_version":1}'
curl -N http://localhost:8088/api/campaigns/$ID/events
```

| Endpoint | Purpose |
| --- | --- |
| `GET /api/campaigns/{id}` | State, brief, targeting, offer, counts, latest revision with assignments, and progress. No customer data and no model call. |
| `POST .../approval` | Approves exactly this revision and audience. Repeating it returns the same result. |
| `POST .../audience` with `{"audience_version"}` | Evaluates the stored rule again after the audience changed. The result needs a new review. |
| `GET .../events` | `progress` events with counts from stored results. Each one is complete, so reconnecting loses nothing. A `ping` every five seconds lets the page notice a silent connection. |

The review shows when the audience was counted. If that was more than 15 minutes ago, approval also checks that everybody is still inside the time window. Cart, purchases, city, names and consent are always checked.

Approval answers 409 with `content_changed`, `audience_changed`, `audience_empty`, `content_missing` or `campaign_approved` and then changes nothing.

A campaign is `draft` until approved, then `queued`, `sending`, `completed` or `completed_with_failures`. After approval this is derived from its deliveries:

| Delivery | Meaning |
| --- | --- |
| `pending` | Waiting, in progress or waiting for a retry |
| `accepted` | The provider took the message. It does not mean that a person received it. |
| `skipped` | Nothing was sent: consent withdrawn, purchase, empty or unknown cart, or customer deleted |
| `failed` | The provider certainly did not accept it: it refused the message, or nothing could be sent for 24 hours |
| `unknown` | A request may have been accepted, but nobody could confirm it and sending again was not allowed |

To watch a withdrawal take effect, hold SMS back, approve in the browser, withdraw and release:

```sh
db() { docker compose exec -T postgres psql -U campaign -d campaign -c "$1"; }
db "UPDATE channel_pacing SET paused_until = now() + interval '1 hour' WHERE channel = 'sms'"
# approve the example campaign in the browser, then:
db "UPDATE customers SET sms_consent = false WHERE id = 6"
db "UPDATE channel_pacing SET paused_until = now()"
db "SELECT channel, status, reason, count(*), sum(attempts) AS attempts FROM deliveries GROUP BY 1, 2, 3"
db "SELECT customer_id, channel, status, reason, attempts FROM deliveries WHERE customer_id = 6"
db "SELECT channel, count(*), count(DISTINCT idempotency_key) FROM provider.acceptances GROUP BY 1"
db "UPDATE customers SET sms_consent = true WHERE id = 6"
```

The page ends with one skipped message and everything else accepted. Customer 6 is one of the six fixtures.

### Failures and retries

| The provider | What happens |
| --- | --- |
| 429 | The whole channel pauses for `Retry-After`, in seconds or as a date, however long it is. Only values above 30 days are cut, as a mistake. Costs the message no retry. |
| 503, no connection, timeout, 401, 403, 404 | The channel pauses, starting at one second and doubling up to a minute. Then one request tests it. |
| 500 and other unclear answers | This message backs off. A `Retry-After` on any 5xx pauses the channel for that time. It has 10 such retries. Three bad answers in a row pause the channel. |
| 400, 413, 415, 422 | Final: `failed`. |
| 409, the key belongs to another message | Final: `unknown`, never sent again. |

SMS and email pause independently. Messages that are still waiting 24 hours after the approval end as `failed`, also during a pause. After any answer that leaves the result open, the worker asks the provider by key before it sends again. "Not found" counts only 10 seconds after the request.

To see it, start the stack with failure simulation, which is off by default, and set rules before you approve:

```sh
PROVIDER_SIMULATION=on docker compose up --build -d
simulate() { docker compose exec -T mock-provider wget -qO- --post-data "$1" http://127.0.0.1:8080/simulation; }
simulate '[{"on":"send","channel":"sms","times":1,"status":429,"retry_after":"20"}]'  # SMS waits 20 seconds, email continues
simulate '[{"on":"send","times":1,"drop":"after"}]'  # accepted, but the answer is lost
simulate '[{"on":"send","status":503}]'              # an outage, until the next line
simulate '[]'
```

Rules apply in order and by count, never at random. Fields: `on` (`send` or `lookup`), `channel`, `times` (0 means until replaced), `status`, `retry_after`, `delay_ms` and `drop` (`before` or `after` acceptance).

## Logs and metrics

```sh
curl -s http://localhost:8088/api/metrics | grep ^smartcampaign
docker compose exec worker wget -qO- http://127.0.0.1:8080/metrics | grep ^smartcampaign
docker compose logs -f api worker
```

The format is Prometheus text. There are two kinds of values:

- **Stored state**, from the API: read from PostgreSQL on each request. It survives restarts and is the same on every API process, so do not add it up over replicas.
- **Events**, names ending in `_total` or `_seconds`: counted by the process that did the work. They start at zero with it, so add them up over processes.

| Question | Metric |
| --- | --- |
| How did the deliveries end? | `smartcampaign_deliveries{channel,status}`: one per person and channel, however often it was tried |
| How many attempts, and how many were repeats? | `smartcampaign_delivery_attempts`, `smartcampaign_delivery_repeated_attempts` |
| Is the queue stuck? | `smartcampaign_queue_oldest_due_seconds`, `smartcampaign_deliveries_unresolved` |
| Is a channel paused, and why? | `smartcampaign_channel_pause_remaining_seconds`, `smartcampaign_channel_pauses_total{cause}` |
| What does the provider answer? | `smartcampaign_provider_responses_total{channel,result}`, `smartcampaign_provider_request_seconds` |
| Recovery | `smartcampaign_reconciliation_lookups_total{result}`, `smartcampaign_reclaimed_deliveries_total`, `smartcampaign_delivery_retries_total` |
| How long from approval to acceptance? | `smartcampaign_delivery_seconds` |
| Campaigns | `smartcampaign_campaigns{state}`, `smartcampaign_audience_previews_total{result}`, `smartcampaign_content_generations_total{result}`, `smartcampaign_approvals_total{result}` |
| Model and query | `smartcampaign_model_call_seconds{call}`, `smartcampaign_audience_query_seconds`, `smartcampaign_claude_tokens_total{direction}` |

`accepted` means accepted by the provider, never received by a person. Attempts are recorded just before the request leaves, so a worker killed in between can leave one more attempt than the provider saw. Logs and metrics contain campaign and delivery IDs (logs only), counts and error types, but no names, contact details, briefs, message texts or keys.

## Services

| Service | Role |
| --- | --- |
| `web` | Vue 3 app served by nginx with a self-hosted DM Sans font (SIL Open Font License). nginx forwards `/api/*` to the API. The only published port. |
| `api` | Go HTTP API. `/healthz` reports the process, `/readyz` also checks the database. |
| `worker` | Claims deliveries from PostgreSQL, checks consent and cart, and calls the provider. More can run at once: `docker compose up --scale worker=2`. |
| `mock-provider` | Stand-in for the SMS and email provider: `POST /messages` with an `Idempotency-Key`, and `GET /messages/{key}`. Keeps its own `provider` schema and is not published. |
| `migrate` | Applies migrations and seed data on each start, then exits. |
| `postgres` | PostgreSQL 17 with a named volume. |

A service that crashes is started again. One that you stop stays stopped, and `migrate` never repeats a failure.

A kept database ages, because the timestamps do not move: about 30 days after seeding nobody is left in a 30-day window. To start with fresh dates, `docker compose down -v` deletes the database, including any changes.

See [DECISIONS.md](DECISIONS.md) for design choices and [REQUIREMENTS.md](REQUIREMENTS.md) for the checklist.

## Limitations

- The offer check on drafts knows digits and a short list of phrases. It does not notice other claims, such as "stocks are running out" or "new members only". The marketer must read the drafts.
- A closed tab does not remember an unanswered approval. The campaign's address shows what was stored.
- A cart reminder can wait for a long provider cooldown, but it expires 24 hours after the approval. `UPDATE channel_pacing SET paused_until = now()` ends a pause early.
- Work is sent in the order it became due, so a retry or a small campaign waits behind a large one, about 70 seconds per 5,000 messages.
- Lookups of uncertain deliveries do not count towards the rate limit, because they send nothing.
- Anyone who knows a campaign's address can open and approve it. There are no accounts. Stored campaigns are never deleted.
- For 15 minutes after the count, somebody whose cart addition has just left the time window can still get the message.
- A withdrawal during the milliseconds between the last check and the provider's receipt comes too late. A request cannot be recalled.
- A message that could not be sent for 24 hours ends as `failed`. Both this and the retry limits are constants, not settings.
- `unknown` results are not looked up again later, and there is no manual retry.
- The rate limit controls when requests leave, at about 72 per second and channel. A slow provider lowers this, because at most 10 requests per channel are open: 40 per second at 250 ms, however many workers run. Arrival times were measured on one machine and are not guaranteed: a network that holds requests for a long time could release them together.
- Claude's accuracy, latency and cost are unmeasured. Whether the API accepts our two schemas is checked against its documentation, not against the API.
- The metrics have no dashboard, alerts or history. A Prometheus server could collect them as they are.
- New drafts replace all messages. Rewriting only the SMS or the email is not possible yet.
- Only the cart reminder segment is supported. One city, one window and both channels are always required.
- The discount, city and window must be written explicitly, with digits. "Yüzde otuz" and "last month" are rejected.
- The backend compares city, window and discount with the brief and checks for a few critical contradictions, such as customers who purchased, an excluded city or a VIP criterion. This is a short word list, not language understanding. If a live model ignored "students" or "WhatsApp", these checks would not notice. The marketer must review the listed conditions.
- A dash directly before a percentage is read as a minus sign, so `sale - 10% off` is rejected. Use a comma instead.
- The same checks can reject a harmless brief, for example one that mentions "160 characters", a "premium" tone or only one channel name, as in "keep the SMS short".
- Building the web image runs the frontend unit tests (character counting, response validation, stale requests). `make test` checks the page over HTTP. Only `make test-browser` runs a browser.
- Database credentials are fixed for local use. PostgreSQL is not published to the host.
