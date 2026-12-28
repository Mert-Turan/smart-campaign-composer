# Smart Campaign Composer | Delivery plan

**Status: planning only. No implementation has started.** Reading this file does not authorize work. For the preparation session, follow only the explicit setup prompt and stop. Later, work on one requested outcome at a time. No automatic commits, pushes or deployments.

## What the demo must prove

A marketer asks for a friendly 30% discount reminder for Istanbul customers who added an item to their cart in the last 30 days and did not purchase. They see the audience, watch SMS and email drafts stream in, edit the copy, approve it once and follow delivery live. Only synthetic customers and a mock HTTP provider are used.

The first design question is what “did not purchase” means. Proposed interpretation: the latest cart addition falls within the window and no purchase occurred at or after that addition. A purchase before the cart addition does not disqualify the customer. Make that interpretation visible in the preview. Confirm the time boundary and ambiguity policy before coding.

### A small acceptance example

Freeze the test clock. Use these fixtures alongside several thousand deterministic seed customers. All rows are in Istanbul unless specified. Both channels are selected.

| Customer | Last cart | Purchase | SMS / email consent | Expected |
| --- | --- | --- | --- | --- |
| A | 5 days ago | 8 days ago | yes / yes | Both |
| B | 6 days ago | 2 days ago | yes / yes | Outside segment |
| C | 10 days ago | none | no / yes | Email only |
| D | 31 days ago | none | yes / yes | Outside segment |
| E, Ankara | 3 days ago | none | yes / yes | Outside segment |
| F | 2 days ago | none | yes / no | SMS only |

For these six rows alone: 3 matched people, 2 eligible SMS, 2 eligible emails, 4 planned deliveries. Revoke F's SMS permission after approval but before dispatch. Expect 3 unique provider acceptances and 1 skipped delivery. Approve twice, restart a worker and reload the page. The counts must still reconcile. The distinction between people and messages belongs in the UI.

## Proposed architecture and open decisions

Use Vue 3 + TypeScript (the artifact specifically names Vue), a Go API and worker sharing one codebase, PostgreSQL and a separate mock HTTP provider. Start with database-backed jobs so approval and enqueue can commit together. Stream draft text and dashboard updates over SSE. Keep API and worker responsibilities separate. No production infrastructure is needed.

Decide by testing the riskiest assumptions. Document the alternative, reason, measured result and limitation in DECISIONS.md when a choice is made.

- Can a shared PostgreSQL limiter enforce the limit at actual dispatch under contention? Measure provider arrival times. If it fails, revisit dispatch coordination before adding infrastructure.
- Can draft text stream while the model's final structured response is still incomplete? Treat streamed fragments as provisional plain text. Only a complete, validated revision can be approved.
- Can a retry distinguish a lost response from a rejected message? Require durable idempotency in the mock provider. State what guarantee is lost with a provider that lacks it.

## Seven calendar days, five working days

Work on days 1, 2, 3, 6 and 7 only. Keep one browser-to-provider flow runnable and extend it with each change. The checks below are targets, not completed results. If a check fails, fix it before building on it. Record the command, result and remaining risk as you go.

### Day 1 — Send one approved campaign end to end

- Start with the six fixtures above, a fixed clock and one deterministic mock brief. Define the validated segment format and the delivery identity (campaign, customer, channel) before wiring the UI. Use the same backend validation path for mock and real responses.
- Bring up Vue, Go API, worker, PostgreSQL and a separate mock HTTP provider with `docker compose up`. Include migrations, repeatable seed and readiness checks. Require no .env, credentials or manual database commands.
- Show the audience and editable drafts in Vue. Approve a specific revision and create unique delivery jobs in one transaction. Have one worker check permission and send over HTTP. Show persisted results live via SSE. Keep the first UI small.
- As soon as the first browser smoke test passes locally, run the same keyless `make test` in GitHub Actions on pull requests and pushes to main. Make only invokes Docker Compose. Containerize runtimes, browser and test tools, isolate test data and document the direct Compose equivalent for Windows. If CI setup stalls, keep the local test and continue with day 2.
- **Check** — From an empty database, verify 3 people, 4 planned deliveries, zero calls before approval and 4 unique acceptances with permissions unchanged. Repeat with existing data using a new campaign. Verify no duplicate seed and that a failing assertion fails the command.

### Day 2 — Verify who receives what and recover from lost responses

- Extend the same flow to several thousand deterministic customers. Keep the six-row test isolated. Resolve the cart time boundary and test purchases before, at and after the cart event. Reject ambiguous or unsupported conditions without broadening the audience.
- Treat briefs as untrusted data. Validate JSON fields, operators, types, bounds, nesting and placeholders. Compile only allowlisted rules into parameterized queries. Give the model no SQL, recipient list, consent override or send capability.
- Exercise the streaming contract with mock chunks and a recorded or synthetic Claude response fixture. Stream both drafts as provisional text. Support edits and `{{first_name}}`. Define character counting and enforce SMS ≤160 and email subject ≤80 after edits and personalization. Block partial, stale or invalid approvals.
- Freeze the approved audience and revision. Guard the approval transition, claim jobs atomically with expiring leases and reject stale completions. Recheck consent immediately before every attempt. Document what happens once a request is in flight. Persist accepted keys at the provider across restarts and reuse each key on retries.
- **Check** — Compare exact IDs and channel counts. Test injection, malformed rules, interrupted streams and long names. Race two approvals. With dispatch paused, revoke F's SMS consent after approval. Resume, drop an acceptance response and restart a worker before local completion. Expect 3 unique provider acceptances and 1 skip after recovery. Count provider acceptance separately from device delivery.

### Day 3 — Stress the working flow before the break

- Use the durable delivery keys from day 2 before enabling automatic retries. Simulate delays, 5xx, dropped connections and 429 responses. Respect both Retry-After formats (seconds and HTTP date). Define a fallback for invalid headers, bounded backoff with jitter, retry exhaustion and permanent errors.
- Enforce 100 attempts per channel in any rolling second across workers and campaigns, including retries. Measure at the provider with two workers, concurrent SMS and email, and traffic crossing a second boundary. Adjust dispatch coordination if measured arrivals exceed the limit.
- **Check** — Use scripted failures and a controlled clock for retry timing. Run the browser flow, reload mid-send and reconcile unique jobs with provider records. Verify retries do not inflate totals. Record any failed check and the smallest reproduction.
- **Before stopping** — Keep the last working mock flow reproducible. Record the last passing revision, test commands, CI status and first unresolved issue for day 6. No process needs to stay running. If a critical check remains red, reserve day 6 for core work and suspend bonuses.

### Days 4 and 5 — New Year break

No planned work, monitoring, approvals or scheduled checks. Assume zero availability. Day 6 starts from the saved day 3 state even if nobody opens the project during the break.

### Day 6 — Complete integration and close gaps

1. Restart from day 3 and rerun the smoke test. Address any failed reliability checks first.
2. Finish the Claude adapter against the tested contract. Read optional `ANTHROPIC_API_KEY` server-side and include .env.example. Missing key selects mock. Tests always force mock. Surface real API errors explicitly.
3. Run a small evaluation set with expected and observed IDs, channel counts and content checks. Include boundary dates, no matches, unknown fields, wrong discounts and injection attempts. Label mock evidence as contract tests. Report live model quality only for documented real runs.
4. Complete dashboard states, character counts, SSE reconnect and authoritative reload. Reconcile accepted, pending, retrying, failed and skipped totals. Verify health and metrics endpoints without personal data or identifiers in labels. Manually edit a draft, interrupt a stream and inspect a failure.
5. **Check** — Run the complete keyless suite and review the diff. Update README, DECISIONS and CLAUDE.md with tested commands, trade-offs and limitations. Only use remaining time for bonuses if mandatory checks pass.

### Day 7 — Verify and submit

Freeze features. Use a fresh clone and empty volumes for the submission checks below. Fix release blockers, rerun affected checks and repeat the clean run after the last change. Finish documentation and session review before sending the public repository link. Keep this day free of planned feature development.

## Bonus priorities and cut order

Keep CI early because it reruns the same local checks throughout development. If setup slipped, retry on day 6 after core checks. Add only bonuses that can be tested before the feature freeze.

| Drop first to last | Optional work | Dependency and evidence |
| --- | --- | --- |
| 1 | A/B variants | Deferred unless all higher priorities fit. Verify variant assignment, approval and separate totals. |
| 2 | Recipient language | Requires stable editing and approval. Preview Turkish and English, define fallback and verify discounts, placeholders and limits. |
| 3 | Release packaging | Requires green CI. Package tested images and a Compose manifest on main, then smoke-test the bundle. No hosted deployment. |
| 4 | Scheduled sending | Reuse persisted job eligibility times. Display the time zone, store UTC and test before/at due time, restart and consent withdrawal. |
| 5 | CI pipeline | Keep a working pipeline. If blocked, document the gap and retain the identical local Docker suite. |

Never cut mandatory tests, session review or the clean installation check to keep a bonus.

## Human review and submission

- For each change, state the expected outcome, inspect the diff, run the check personally and report actual findings in your own words. Ask for alternatives only where a real decision exists. Do not manufacture disagreements or evidence.
- Make small, meaningful commits. Never squash, rebase away history or force push. Keep README.md, DECISIONS.md and a tracked project-specific CLAUDE.md accurate as commands and rules become real. Preserve an honest limitations section.
- Keep original sessions privately from the first planning conversation onward. Commit case-related Claude Code raw JSONL including tool results, plus ChatGPT exports or share links and other AI records under ai-sessions/. A Claude Code /export alone is insufficient. In ai-sessions/README.md disclose tool purpose, prompt assistance and any unshareable session with its reason.
- Mask secrets and personal information before the first commit of any record. Never publish an unreviewed personal chat link. Preserve the rest of the original record. Include work through the last change, then verify the final checkout.
- From a fresh clone run `docker compose up` without .env and `make test` without API access. Verify docs, exact commands and public repository visibility. Reply All with the repository link and keep it public through review.
