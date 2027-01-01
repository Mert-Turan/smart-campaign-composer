# Smart Campaign Composer | Working instructions

The whole flow from brief to delivery status runs with a mock model and a mock provider, including simulated failures, 5,000 synthetic customers, metrics and an evaluation. A Claude adapter exists but has only been tested against a local fake API. CI runs `make test` and `make test-browser`. Reading this file does not start implementation.

## Before changing anything

1. Run `git status --short --branch`. Preserve existing work. Read only the relevant IDs in [REQUIREMENTS.md](REQUIREMENTS.md), the requested stage in [PLAN.md](PLAN.md) and the corresponding rationale in [DECISIONS.md](DECISIONS.md).
2. If asked for analysis, stay read-only. For implementation, name the expected behavior and smallest check, then work on the requested slice only. Do not commit, push, deploy or rewrite history without explicit instructions. Preserve the case's original commit history.
3. Use synthetic data, a mock HTTP provider and keyless tests. Never contact real recipients. Keep credentials server-side. Do not print environment variables, read personal session archives or expose secrets in logs.

## Commands and evidence

| Purpose | Command | Availability |
| --- | --- | --- |
| Review changes | `git status --short`, `git diff`, `git diff --cached` | Available in Git. Inspect new untracked files separately. |
| Check whitespace | `git diff --check`, `git diff --cached --check` | Available in Git |
| Start stack | `docker compose up --build` | Available. Web on http://localhost:8088, override with `WEB_PORT`. Without `--build`, source changes are not picked up. |
| Check readiness | `curl -i http://localhost:8088/api/readyz` | Available. 200 when the database answers, otherwise 503. |
| Preview an audience | `POST /api/audience/preview` with `{"brief":"..."}` | Available. `GET /api/mode` tells which model answers. Example and supported briefs in [README.md](README.md). |
| Draft content | `curl -N -X POST http://localhost:8088/api/campaigns/{campaign_id}/content` | Available. Edits go to `/revisions`. Contract in [README.md](README.md). |
| Review and approve | `GET /api/campaigns/{id}`, `POST .../approval`, `POST .../audience`, `GET .../events` | Available. Contract and a consent withdrawal walkthrough in [README.md](README.md). |
| Force frontend tests | `docker build --no-cache-filter=build ./web` | Available. `make test` may reuse a cached run for unchanged files. |
| Run suite | `make test` | Available. Building the web image runs the frontend unit tests in `web/tests/`. Then runs `go vet`, unit, PostgreSQL, mock evaluation and smoke tests in the isolated `smart-campaign-test` project. Always uses the mock model and no restarts. |
| Evaluation | `make eval` | Available, no key. Update the numbers in README and D2 after adding cases. |
| Live evaluation | `make eval-live` | Costs money. Never run it without explicit approval. |
| Logs and metrics | `curl -s http://localhost:8088/api/metrics`, `docker compose exec worker wget -qO- http://127.0.0.1:8080/metrics` | Available. Definitions in [README.md](README.md). |
| Browser tests | `make test-browser` | Available. Chromium in a separate image, `browser/`. Run it after changes to navigation, approval or progress. |
| Measure send rates | `make measure` | Available, about five minutes. Run it after changes to pacing, retries or the worker, and update the table in D5. |
| Simulate failures | `PROVIDER_SIMULATION=on docker compose up --build`, then rules as in [README.md](README.md) | Available, off by default |

Update this table as commands become runnable. The direct Compose equivalent is in [README.md](README.md). Never invent passing results. Report what was run, actual outcomes, outstanding risks and how the developer can reproduce the check. Keep personal review separate from automated checks.

## Architecture and rules

- Layout: `backend/cmd/` holds one main per process (`api`, `worker`, `migrate`, `mockprovider`), `backend/internal/` shared code, `backend/smoke/` stack tests, `web/` the Vue app. Add schema changes as new numbered files in `backend/internal/database/migrations/`. Never edit an applied one.
- `internal/brief` reads explicit facts from text, `internal/percent` holds exact discounts in basis points (JSON carries the percentage), `internal/llm` holds the model adapters (`Mock`, `Claude`), `internal/segment` owns the contract, validation, audience query and endpoint. Adapters return raw JSON and never bypass `segment`.
- `internal/content` owns drafts: contract, validation, name assignment, revisions, SSE and edits. Model output and edits go through the same `Check`. Content requests identify a stored campaign and never carry targeting, counts or an offer. Only validated content is stored, always as a new revision, never as an update. The model gets `content.Input` only: no customers and no raw brief.
- `internal/campaign` owns review, approval, audience refresh and progress. `internal/delivery` owns the queue, the rate limit and the worker. `internal/provider` is the mock company: nothing else may touch its `provider` schema, except tests.
- Every write to a draft campaign takes the campaign's row lock and checks `approved_at IS NULL`. Approval reads only after it has the lock. Never render or change a delivery's text after approval. Campaign state is derived in `loadProgress`: do not store it.
- `queue.begin` is the only way to send a request. One transaction locks the channel, takes the slot, counts open requests over all workers, checks lease, consent and cart, and marks the attempt as uncertain. Do not split it, and do not raise `minGap`'s rate or `maxOpen` without `make measure`. Resolve an uncertain delivery with a lookup before anything else, and never label it skipped or failed without a definite answer. Keep `GetBody` nil in the provider client.
- `client.classify` decides what an answer proves. `Retry-After` is honored in full up to `maxCooldown`. Never shorten it. While a channel is paused, `claim` still takes uncertain and expired deliveries. Trouble of the provider pauses the channel (`queue.pause`) and costs the delivery nothing. Only unclear answers use up `retries_used`. The mock provider stores a request before it processes it.
- Never call the Claude API from tests or without explicit approval: use a local fake server. A key selects `Claude`, and a failing live call never falls back to the mock. Contracts have no nulls, so `segmentSchema` must not produce any. Look up the current API documentation before changing `claude.go`. Never log a brief, a response body or the key.
- A provider hook in a test may pass a request on once: the body is used up afterwards. To delay a response, record it and write it later, as `slowly` does. A rate scenario states the traffic it must cause and goes through `verify`, without exceptions.
- Delivery tests use their own database (`newShop`), because the stack's worker claims everything in `campaign_test`. Hold a channel back with `channel_pacing.paused_until` instead of sleeping.
- Read draft streams with `fetch`, not `EventSource`, which would reconnect and start another generation. Progress is a GET whose events are complete, so there `EventSource` is right. `useContentDraft` keeps streamed text apart from the marketer's draft and offers unseen stored revisions as `newer`. Never move to a revision the marketer has not seen. `lib/render.ts` mirrors the rendering in `internal/content` for the live preview: change both together, with both copies of `render.json`.
- In `web/src`, `lib/` holds logic without markup, `components/` the views and `styles.css` the design tokens. `lib/audienceApi.ts` validates every response before the page uses it: update it with the Go contract. It checks only that the displayed values agree with each other, never who qualifies. `lib/failureText.ts` shows backend messages only for the three 422 codes. `useAudiencePreview` drops the result, the error and the request in flight whenever the brief changes. Never show a preview any other way. No `v-html`, hardcoded counts or remote assets.
- `lib/navigation.ts` decides which step an address may show, `useNavigation.ts` owns the History API. Opening an address, Back and Forward only load data: they never create, generate or approve. Answers that arrive after the marketer moved on are dropped (`visit` in `App.vue`). An approval belongs to the tab, not to the view: `useCampaign` keeps it in `approvals` and `approvalStore.ts` until its result is known, and never aborts or repeats it. Without an answer it looks up the stored state. Never claim that nothing was sent without knowing it.
- Animate only transforms and opacity. `lib/morph.ts` moves the card background, not the card.
- `internal/database/customers.go` generates the demo customers from their ID. Changing it changes every count in README and `customers_test.go`. They are added once per database, marked in `schema_migrations`. `compose.test.yaml` switches them off, so the stack tests keep six.
- Metrics: stored facts belong in `campaign.Collector`, events in counters next to the code that causes them. Labels only with a fixed set of values. Never log or label names, contact details, briefs, message texts or keys.
- Model failures carry a code from `internal/model`. A new code needs a text in `failureText.ts`.
- `compose.test.yaml` has no way to the internet. Only `compose.live.yaml` adds one, for `make eval-live`. Expected evaluation results are written by hand, never copied from the output.
- The API uses the real UTC clock. Seed times are relative to first insertion. Tests pass T = 2026-12-28 09:00 UTC explicitly inside a rolled-back transaction (`withFixtures`). Never add a clock override to the API. Seeding inserts missing rows only and must not overwrite existing state.
- `segment/semantics.go` and `segment/channels.go` hold a few critical contradiction checks for any model. Keep them short and do not copy the mock's grammar into them. Add a stub-model test for each new check.
- Never let the mock ignore an unknown word, and never add adjectives to its filler words. Tone words count only when tied to the message. Add new wording to `mock.go`, `briefs.json` and the README together.
- Vue 3 and TypeScript display previews and SSE progress. Go owns validation, approval and dispatch. API and worker share a codebase. PostgreSQL stores revisions, deliveries and channel timing. Use a separate mock HTTP provider.
- Treat briefs, generated JSON and names as untrusted. Validate rules before compiling parameterized queries. No model-generated SQL, recipient lists sent to the model, consent override or sending tools.
- Use separate targeting and drafting calls. Stop on ambiguous, invalid or empty targeting. Never approve partial output. Limit `{{first_name}}` to a greeting field. Show named and neutral previews and counts. Validate final Unicode code points in Go and Vue, with caps of 160 for SMS and 80 for email subjects.
- Approve one reviewed revision atomically with unique jobs. Freeze payloads. Recheck channel consent and relevant cart conditions immediately before every attempt. Never add recipients after approval.
- Follow D4–D6 for pacing, retries and uncertain results. Keep HTTP outside database transactions. Distinguish people, logical deliveries, attempts and provider acceptances. No invented dashboard counts.
- Keep original AI records private until reviewed. Only add case-related records to ai-sessions/ after masking credentials and personal information. Preserve tool results and disclose prompt assistance. Never bulk-stage this directory.

## Before handing back a change

Map checks to requirement IDs. Update documentation when behavior changes. Flag any unverified assumption. Do not introduce optional services or features to compensate for untested core behavior. Leave days 4 and 5 free of required work.
