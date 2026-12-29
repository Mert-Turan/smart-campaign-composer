# Smart Campaign Composer

A marketer describes a campaign, reviews the audience and drafts, approves once and follows delivery. Only synthetic customers and a mock provider are used.

**Current state:** a brief becomes a validated audience preview, then streamed SMS and email drafts that can be edited and saved. The marketer reviews and approves one version, and a worker sends it to a mock provider while the page shows the stored results. A mock model writes the drafts. Live Claude calls are not implemented yet.

## Run

Requires Docker with Compose 2.24.4 or later. No `.env` file, API key or local runtime is needed.

```sh
docker compose up --build
```

Open <http://localhost:8088>. If that port is taken, copy `.env.example` to `.env` and change `WEB_PORT`.

`docker compose down` stops the stack and keeps its data. Adding `-v` also deletes the database volume.

Write a brief or choose **Use example brief**, then **Analyze audience**. The page shows who matches, how many messages each channel would carry and the rules the backend applied. **Edit brief** returns to the text and discards the preview, so a changed brief always needs a new analysis.

**Continue to content** streams the drafts. They are read-only while they are written and are kept only when the complete draft passes validation. Then edit them, switch the preview between the versions with and without a name, try another example name and **Save changes**. Going back to the audience keeps the drafts. Editing the brief discards them, and asks first if you changed them. The first name is a fixed token in the greeting, so typing around it cannot break it.

**Continue to review** shows the saved version, both variants with their customer counts, the audience and the rules. **Approve & send 4 messages** creates the deliveries, and the page follows them. The address `/campaigns/<id>` reopens a campaign after a reload, before and after approval.

The page always says "Mock mode", because the mock is the only model so far.

## Test

```sh
make test
```

This builds a separate `smart-campaign-test` project with an in-memory database and no published ports, runs the checks in containers, removes the project and exits non-zero on failure.

Without Make, for example on Windows, run these in order. The third command's exit code is the test result. The last command must succeed too.

```sh
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml build
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml run --rm test
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
```

GitHub Actions runs the same `make test` on pull requests and pushes to `main` ([workflow](.github/workflows/ci.yml)). It needs no keys or `.env` file. A new runner has no build cache, so the frontend tests always run there. Locally Docker may reuse them for unchanged files: `docker build --no-cache-filter=build ./web` forces a run.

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
| 502 | The model failed, broke its contract or contradicted the brief |
| 503 | The audience query failed |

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

[`briefs.json`](backend/smoke/testdata/briefs.json) lists briefs with hand-written expected customer IDs, counts or errors. [`content.json`](backend/smoke/testdata/content.json) lists briefs with the expected offer, greeting and length of the drafts. `make test` runs both through the mock and the real validation and query code. This checks our contract. It is not evidence of Claude's accuracy, which has not been measured.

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
- Every percentage equals the validated offer, and both bodies mention it. Limits such as "up to" and amounts of money are refused.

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
| `GET .../events` | `progress` events with counts from stored results. Each one is complete, so reconnecting loses nothing. |

Approval answers 409 with `content_changed`, `audience_changed`, `audience_empty`, `content_missing` or `campaign_approved` and then changes nothing.

A campaign is `draft` until approved, then `queued`, `sending`, `completed` or `completed_with_failures`. After approval this is derived from its deliveries:

| Delivery | Meaning |
| --- | --- |
| `pending` | Waiting, in progress or waiting for a retry |
| `accepted` | The provider took the message. It does not mean that a person received it. |
| `skipped` | Nothing was sent: consent withdrawn, purchase, empty or unknown cart, or customer deleted |
| `failed` | The provider certainly did not accept it, and the attempts are used up or it refused the message |
| `unknown` | A request may have been accepted, but nobody could confirm it and sending again was not allowed |

To watch a withdrawal take effect, hold SMS back, approve in the browser, withdraw and release:

```sh
db() { docker compose exec -T postgres psql -U campaign -d campaign -c "$1"; }
db "UPDATE channel_pacing SET next_at = now() + interval '1 hour' WHERE channel = 'sms'"
# approve the example campaign in the browser, then:
db "UPDATE customers SET sms_consent = false WHERE id = 6"
db "UPDATE channel_pacing SET next_at = now()"
db "SELECT customer_id, channel, status, reason, attempts FROM deliveries ORDER BY created_at DESC, customer_id LIMIT 4"
db "SELECT recipient, channel, accepted_at FROM provider.acceptances ORDER BY accepted_at DESC LIMIT 4"
db "UPDATE customers SET sms_consent = true WHERE id = 6"
```

The page ends with 3 accepted and 1 skipped.

## Services

| Service | Role |
| --- | --- |
| `web` | Vue 3 app served by nginx with a self-hosted DM Sans font (SIL Open Font License). nginx forwards `/api/*` to the API. The only published port. |
| `api` | Go HTTP API. `/healthz` reports the process, `/readyz` also checks the database. |
| `worker` | Claims deliveries from PostgreSQL, checks consent and cart, and calls the provider. More can run at once: `docker compose up --scale worker=2`. |
| `mock-provider` | Stand-in for the SMS and email provider: `POST /messages` with an `Idempotency-Key`, and `GET /messages/{key}`. Keeps its own `provider` schema and is not published. |
| `migrate` | Applies migrations and seed data on each start, then exits. |
| `postgres` | PostgreSQL 17 with a named volume. |

The seed contains the six fixtures from [PLAN.md](PLAN.md), with timestamps relative to the moment each row is first inserted. Existing rows are never overwritten, so a kept database ages: customers leave the 30-day window about 20 days after seeding. To start with fresh dates, `docker compose down -v` deletes the database, including any changes.

See [DECISIONS.md](DECISIONS.md) for design choices and [REQUIREMENTS.md](REQUIREMENTS.md) for the checklist.

## Limitations

- The offer check on drafts knows digits and a short list of phrases. It does not notice an offer described in other words, such as "buy one get one", or a claim such as free shipping. The marketer must read the drafts.
- Anyone who knows a campaign's address can open and approve it. There are no accounts. Stored campaigns are never deleted.
- A draft can be approved long after its preview. The 30 days still count from the preview, while cart, purchases, names and consent are checked again.
- A withdrawal during the milliseconds between the last check and the provider's receipt comes too late. A request cannot be recalled.
- Retries are basic: five attempts, 2 to 16 seconds apart. `Retry-After` is not read yet, and the mock provider does not simulate failures, delays or 429 yet. Tests inject them.
- `unknown` results are not looked up again later, and there is no manual retry.
- The rate limit controls when requests leave. Arrival times were measured on one machine and are not guaranteed on a real network.
- There are no metrics yet.
- New drafts replace all messages. Rewriting only the SMS or the email is not possible yet.
- Only the cart reminder segment is supported. One city, one window and both channels are always required.
- The discount, city and window must be written explicitly, with digits. "Yüzde otuz" and "last month" are rejected.
- The backend compares city, window and discount with the brief and checks for a few critical contradictions, such as customers who purchased, an excluded city or a VIP criterion. This is a short word list, not language understanding. If a future live model ignored "students" or "WhatsApp", these checks would not notice. The marketer must review the listed conditions.
- A dash directly before a percentage is read as a minus sign, so `sale - 10% off` is rejected. Use a comma instead.
- The same checks can reject a harmless brief, for example one that mentions "160 characters", a "premium" tone or only one channel name, as in "keep the SMS short".
- Building the web image runs the frontend unit tests (character counting, response validation, stale requests). `make test` checks the page over HTTP but does not run a browser yet.
- Database credentials are fixed for local use. PostgreSQL is not published to the host.
