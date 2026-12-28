# Smart Campaign Composer

A marketer describes a campaign, reviews the audience and drafts, approves once and follows delivery. Only synthetic customers and a mock provider are used.

**Current state:** the backend turns a brief into a validated audience preview using a mock model. The page still shows only backend readiness. Draft generation, approval and delivery are not implemented yet.

## Run

Requires Docker with Compose 2.24.4 or later. No `.env` file, API key or local runtime is needed.

```sh
docker compose up --build
```

Open <http://localhost:8088>. If that port is taken, copy `.env.example` to `.env` and change `WEB_PORT`.

`docker compose down` stops the stack and keeps its data. Adding `-v` also deletes the database volume.

## Test

```sh
make test
```

This builds a separate `smart-campaign-test` project with an in-memory database and no published ports, runs the checks in a container, removes the project and exits non-zero on failure.

Without Make, for example on Windows, run these in order. The third command's exit code is the test result. The last command must succeed too.

```sh
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml build
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml run --rm test
docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml down -v --remove-orphans
```

## Audience preview

```sh
curl -i http://localhost:8088/api/audience/preview \
  -H 'Content-Type: application/json' \
  -d '{"brief":"Send a friendly 30% discount reminder to Istanbul customers who added an item to their cart in the last 30 days and did not purchase."}'
```

The response holds the interpreted conditions, the offer, counts and any tone or length wishes quoted from the brief in `content_preferences`. It never contains customer records. Preferences do not affect the audience and are kept for the future drafting step. `status` is `eligible`, `no_matches` or `no_consent` (people match, but no channel is allowed). Nothing is stored.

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

[`backend/smoke/testdata/briefs.json`](backend/smoke/testdata/briefs.json) lists briefs with hand-written expected customer IDs, counts or errors. `make test` runs them through the mock and the real validation and query code. This checks our contract. It is not evidence of Claude's accuracy, which has not been measured.

## Services

| Service | Role |
| --- | --- |
| `web` | Vue 3 app served by nginx, which forwards `/api/*` to the API. The only published port. |
| `api` | Go HTTP API. `/healthz` reports the process, `/readyz` also checks the database. |
| `worker` | Go process that connects to PostgreSQL. It does not process deliveries yet. |
| `mock-provider` | Stand-in for the SMS and email provider. Health endpoint only. |
| `migrate` | Applies migrations and seed data on each start, then exits. |
| `postgres` | PostgreSQL 17 with a named volume. |

The seed contains the six fixtures from [PLAN.md](PLAN.md), with timestamps relative to the moment each row is first inserted. Existing rows are never overwritten, so a kept database ages: customers leave the 30-day window about 20 days after seeding. To start with fresh dates, `docker compose down -v` deletes the database, including any changes.

See [DECISIONS.md](DECISIONS.md) for design choices and [REQUIREMENTS.md](REQUIREMENTS.md) for the checklist.

## Limitations

- Only the cart reminder segment is supported. One city, one window and both channels are always required.
- The discount, city and window must be written explicitly, with digits. "Yüzde otuz" and "last month" are rejected.
- The backend compares city, window and discount with the brief and checks for a few critical contradictions, such as customers who purchased, an excluded city or a VIP criterion. This is a short word list, not language understanding. If a future live model ignored "students" or "WhatsApp", these checks would not notice. The marketer must review the listed conditions.
- A dash directly before a percentage is read as a minus sign, so `sale - 10% off` is rejected. Use a comma instead.
- The same checks can reject a harmless brief, for example one that mentions "160 characters", a "premium" tone or only one channel name, as in "keep the SMS short".
- The automated tests check the page over HTTP. They do not run a browser yet.
- Database credentials are fixed for local use. PostgreSQL is not published to the host.
