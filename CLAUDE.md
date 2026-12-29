# Smart Campaign Composer | Working instructions

The Compose stack, migrations, six seed fixtures, health endpoints and the Audience and Content steps of the campaign composer, with a mock model, run. A CI workflow exists. Approval, delivery and live Claude calls do not exist yet. Reading this file does not start implementation.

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
| Preview an audience | `POST /api/audience/preview` with `{"brief":"..."}` | Available, mock model only. Example and supported briefs in [README.md](README.md). |
| Draft content | `curl -N -X POST http://localhost:8088/api/campaigns/{campaign_id}/content` | Available, mock model only. Edits go to `/revisions`. Contract in [README.md](README.md). |
| Force frontend tests | `docker build --no-cache-filter=build ./web` | Available. `make test` may reuse a cached run for unchanged files. |
| Run suite | `make test` | Available. Building the web image runs the frontend unit tests in `web/tests/`. Then runs `go vet`, unit, PostgreSQL, mock evaluation and smoke tests in the isolated `smart-campaign-test` project. No browser test yet. Force mock mode once a live adapter exists. |

Update this table as commands become runnable. The direct Compose equivalent is in [README.md](README.md). Never invent passing results. Report what was run, actual outcomes, outstanding risks and how the developer can reproduce the check. Keep personal review separate from automated checks.

## Architecture and rules

- Layout: `backend/cmd/` holds one main per process (`api`, `worker`, `migrate`, `mockprovider`), `backend/internal/` shared code, `backend/smoke/` stack tests, `web/` the Vue app. Add schema changes as new numbered files in `backend/internal/database/migrations/`. Never edit an applied one.
- `internal/brief` reads explicit facts from text, `internal/percent` holds exact discounts in basis points (JSON carries the percentage), `internal/llm` holds model adapters, `internal/segment` owns the contract, validation, audience query and endpoint. Adapters return raw JSON and never bypass `segment`.
- `internal/content` owns drafts: contract, validation, name assignment, revisions, SSE and edits. Model output and edits go through the same `Check`. Content requests identify a stored campaign and never carry targeting, counts or an offer. Only validated content is stored, always as a new revision, never as an update. The model gets `content.Input` only: no customers and no raw brief.
- Read event streams with `fetch`, not `EventSource`. `useContentDraft` keeps streamed text apart from the marketer's draft. `lib/render.ts` mirrors the rendering in `internal/content` for the live preview: change both together.
- In `web/src`, `lib/` holds logic without markup, `components/` the views and `styles.css` the design tokens. `lib/audienceApi.ts` validates every response before the page uses it: update it with the Go contract. It checks only that the displayed values agree with each other, never who qualifies. `lib/failureText.ts` shows backend messages only for the three 422 codes. `useAudiencePreview` drops the result, the error and the request in flight whenever the brief changes. Never show a preview any other way. No `v-html`, hardcoded counts or remote assets.
- Animate only transforms and opacity. `lib/morph.ts` moves the card background, not the card.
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
