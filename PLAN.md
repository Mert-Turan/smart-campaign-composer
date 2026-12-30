# Smart Campaign Composer | Delivery plan

**Status: day 3 work is done except metrics. Added since day 2: simulated failures, delays and 429, `Retry-After`, channel-wide pauses with jitter, recovery after long outages, rate measurements with up to six workers and stalls, an address per step, recovery of a lost approval answer and a Claude adapter tested against a local fake. Open: several thousand seeded customers (R02), metrics (R12), a live trial and evaluation with Claude (optional, needs a key and explicit approval) and the AI session records (R17).** Reading this file does not authorize work. For the preparation session, follow only the explicit setup prompt and stop. Later, work on one requested outcome at a time. No automatic commits, pushes or deployments.

## What the demo must prove

A marketer asks for a friendly 30% discount reminder for Istanbul customers who added an item to their cart in the last 30 days and did not purchase. They see the audience, watch SMS and email drafts stream in, edit the copy, approve it once and follow delivery live. Only synthetic customers and a mock HTTP provider are used.

### Project decisions for the example brief

- Freeze one UTC instant T for the preview revision. Include the latest cart addition in [T − 720 hours, T]. Require a non-empty cart at T and no purchase from that addition through T, including equal timestamps. Earlier purchases and no purchase history both qualify. Show these assumptions in the preview. Apply the cart condition only to this reminder use case.
- Track cart state separately from the last addition timestamp. An empty cart and unknown cart state cannot prove eligibility. If the audience or rendered copy changes before approval, refresh the preview and require review. Never add people after approval. Suppress pending cart reminders on a subsequent purchase or an empty or unverifiable cart. Reconcile any uncertain earlier attempt before labeling the outcome. Consent checks remain mandatory.
- Flag ambiguous or unsupported criteria, identify the problem and let the marketer edit the brief. Disable approval until the revised brief validates. No chat flow.
- Count Unicode code points in Vue and Go after substitution. Test Turkish text, emoji, combining marks and exact limits. SMS billing segments are out of scope.

### A small acceptance example

Freeze the test clock. Use these fixtures alongside several thousand deterministic seed customers. All rows are in Istanbul unless specified. Both channels are selected and all six carts still contain items.

| Customer | Last cart | Purchase | SMS / email consent | Expected |
| --- | --- | --- | --- | --- |
| A | 5 days ago | 8 days ago | yes / yes | Both |
| B | 6 days ago | 2 days ago | yes / yes | Outside segment |
| C | 10 days ago | none | no / yes | Email only |
| D | 31 days ago | none | yes / yes | Outside segment |
| E, Ankara | 3 days ago | none | yes / yes | Outside segment |
| F | 2 days ago | none | yes / no | SMS only |

For these six rows alone: 3 matched people, 2 eligible SMS, 2 eligible emails, 4 planned deliveries. Revoke F's SMS permission after approval but before dispatch. Expect 3 unique provider acceptances and 1 skipped delivery. Approve twice, restart a worker and reload the page. The counts must still reconcile. The distinction between people and messages belongs in the UI.

Run independent variants with the same clock. Empty A’s cart and expect 2 matched people and 2 planned deliveries. Move A’s last addition to exactly T − 720 hours and remove the old purchase to isolate the inclusive boundary. Move it one second earlier to exclude A. Set purchase time equal to the addition to exclude A. Keep the baseline unchanged.

## Architecture and validation

Use Vue 3 + TypeScript (the artifact specifically names Vue), a Go API and worker sharing one codebase, PostgreSQL and a separate mock HTTP provider. Start with database-backed jobs so approval and enqueue can commit together. Stream draft text and dashboard updates over SSE. Keep API and worker responsibilities separate. No production infrastructure is needed.

See [DECISIONS.md](DECISIONS.md) for design choices and [CLAUDE.md](CLAUDE.md) for working instructions. Add measurements and limitations as tests run.

- Does shared PostgreSQL pacing keep actual dispatch within the rolling limit under contention? Measure provider arrival times. If it fails, revisit dispatch coordination before adding infrastructure.
- Can draft text stream while the model's final structured response is still incomplete? Treat streamed fragments as provisional plain text. Only a complete, validated revision can be approved.
- Can a retry distinguish a lost response from a rejected message? Require durable idempotency in the mock provider. State what guarantee is lost with a provider that lacks it.

### Selected design · Two model calls and one approval

This is a project decision for review against R03–R07, not an Insider requirement. Use the same two stages in mock and real adapters. Both calls are per campaign, independent of audience size.

1. **Segment.** Generate a structured audience rule and offer. Validate explicit percentages against the original brief and final drafts. Go validates it, resolves the audience and calculates channel eligibility. Stop on ambiguous, unsupported or invalid criteria. Show a clear empty state and skip the second call when no deliveries are eligible.
2. **Content.** Generate SMS and email together in one streamed response. Pass the campaign intent, channel limits and supported placeholders without sending recipient records or names. The longest name does not set the campaign budget. Stream provisional text only. Require a complete, validated response before approval. If this stage fails, show the error and allow a content-only retry against the current validated segment. Regenerating one channel must preserve edits to the other. A changed brief starts a new revision and discards stale responses.

With a single combined call, generation could start sooner, but invalid targeting could waste draft generation. Two stages isolate validation and allow content-only regeneration at the cost of another request on the successful path. Measure calls, time to first visible text, time to validated preview and tokens when available. Mock results can verify control flow but cannot establish live API cost or latency.

#### Personalized and name-free previews

- Use a controlled greeting slot for `{{first_name}}` and an explicit neutral alternative. Reject placeholders in subjects and bodies. Treat blanks as missing and render names literally with HTML escaping. Go renders both from the same campaign copy without an extra model request. Reject unsupported placeholder positions instead of deleting words from arbitrary free text.
- For each eligible recipient and channel, prefer the named version when the name is present and the rendered message fits. Otherwise use the validated name-free version for that channel. A long SMS must not force a generic email. Never truncate or silently drop a recipient.
- Show both previews and per-channel assignment counts, including zero. The counts must sum to eligible deliveries for each channel. Block approval when the neutral copy violates a limit or any assigned message is invalid. After edits, recalculate counts and lengths and invalidate older previews.
- Recheck audience, names and permissions before approval. If they changed, require fresh review. One explicit action approves both variants and their assignments for a single revision. Freeze the exact rendered content per delivery. Retries reuse that content and the same delivery key. A name change cannot alter approved text. Recheck consent before each attempt.

#### Acceptance checks

- With 5,000 eligible SMS recipients and one overflowing name, expect 4,999 named and one neutral SMS, exactly 5,000 jobs and two model calls on the successful first generation. Test an absent name separately.
- Check SMS at 160 and 161 code points and email subjects at 80 and 81. Verify an over-limit neutral version blocks approval and creates zero jobs. Test an interrupted stream, stale revision, edited greeting and approval replay.
- Verify one model call for invalid or empty targeting, one additional content call for a content-only retry, and zero model calls for manual edits or delivery retries.

## Seven calendar days, five working days

Work on days 1, 2, 3, 6 and 7 only. Keep one browser-to-provider flow runnable and extend it with each change. The checks below are targets, not completed results. If a check fails, fix it before building on it. Record the command, result and remaining risk as you go.

### Review against [REQUIREMENTS.md](REQUIREMENTS.md)

After each stage, compare the working flow with the IDs below. Record the test or manual check, expected and observed results, and any gap in the checklist or linked evidence. Check an item only when all of it is verified. Reopen it after a regression. Review R16–R18 throughout.

| Stage | Requirements to revisit | Evidence to collect |
| --- | --- | --- |
| Day 1 | R01–R03, R05, R08–R10, R12–R14 | Minimal browser flow and first Docker smoke test. Leave partial items open. |
| Day 2 | R02–R08, R10, R14 | Exact audience IDs, rendered lengths, invalid inputs, permission changes and recovery |
| Day 3 | R08–R12, R14 | Two-worker dispatch and arrival timestamps, retry and deduplication results |
| Day 6 | R01–R18 | Close gaps, review evaluation results, browser behavior, documentation and records |
| Day 7 | R01–R19 | Audit every row against the final revision, disclose gaps, verify access and record submission |

### Day 1 — Send one approved campaign end to end

- Start with the six fixtures above, a fixed clock and one deterministic mock brief using separate segment and content stages. Define the validated segment format and the delivery identity (campaign, customer, channel) before wiring the UI. Use the same backend validation path for mock and real responses.
- Bring up Vue, Go API, worker, PostgreSQL and a separate mock HTTP provider with `docker compose up`. Include migrations, repeatable seed and readiness checks. Require no .env, credentials or manual database commands.
- Show the audience and editable drafts in Vue. Preview both greeting variants and approve them together for a specific revision. Create unique delivery jobs in one transaction. Have one worker check permission and send over HTTP. Show persisted results live via SSE. Keep the first UI small.
- As soon as the first browser smoke test passes locally, run the same keyless `make test` in GitHub Actions on pull requests and pushes to main. Make only invokes Docker Compose. Containerize runtimes, browser and test tools, isolate test data and document the direct Compose equivalent for Windows. If CI setup stalls, keep the local test and continue with day 2.
- **Check** — From an empty database, verify 3 people, 4 planned deliveries, zero calls before approval and 4 unique acceptances with permissions unchanged. Repeat with existing data using a new campaign. Verify no duplicate seed and that a failing assertion fails the command.

### Day 2 — Verify who receives what and recover from lost responses

- Start R07 evaluations with multiple documented mock brief patterns and an explicit unsupported case. Try both live calls early only with a configured key and explicit approval. Record mock and live results separately.
- Extend the same flow to several thousand deterministic customers. Keep the six-row test isolated. Test the inclusive 720-hour boundary, empty carts and purchases before, at and after the cart event. Reject ambiguous or unsupported conditions without broadening the audience.
- Treat briefs as untrusted data. Validate JSON fields, operators, types, bounds, nesting and placeholders. Compile only allowlisted rules into parameterized queries. Give the model no SQL, recipient list, consent override or send capability.
- Exercise the streaming contract with mock chunks and a recorded or synthetic Claude response fixture. Stream both drafts as provisional text. Support edits and `{{first_name}}`. Count Unicode code points and enforce SMS ≤160 and email subject ≤80 after edits and personalization. Block partial, stale or invalid approvals.
- Freeze the approved audience and revision. Guard the approval transition, claim jobs atomically with expiring leases and reject stale completions. Recheck consent immediately before every attempt. Document what happens once a request is in flight. Persist accepted keys at the provider across restarts and reuse each key on retries. Test read-only lookup by key after a lost response followed by revocation. Never resend after revocation. Keep unresolved results unknown.
- **Check** — Compare exact IDs and channel counts. Run the personalization and call-count checks above alongside injection and malformed-rule cases. Race two approvals. With dispatch paused, revoke F's SMS consent after approval. Resume, drop an acceptance response and restart a worker before local completion. Expect 3 unique provider acceptances and 1 skip after recovery. Count provider acceptance separately from device delivery.

### Day 3 — Stress the working flow before the break

- Use the durable delivery keys from day 2 before enabling automatic retries. Simulate delays, 5xx, dropped connections and 429 responses. Respect both Retry-After formats (seconds and HTTP date). Define a fallback for invalid headers, bounded backoff with jitter, retry exhaustion and permanent errors.
- Enforce 100 attempts per channel in any rolling second across workers and campaigns, including retries. Start with shared PostgreSQL pacing at about 90 attempts/s per channel (now 80, see D5). Grant only when due, expire stale permits and avoid catch-up bursts. Check every rolling second independently of the pacing algorithm as described in D5. Keep network calls outside transactions. Test a pause after reservation. Measure actual dispatch and provider arrival separately with two workers, concurrent SMS and email, and traffic crossing a second boundary. Investigate bursts at either point. A reservation timestamp alone cannot prove arrival timing. Revisit coordination before adding Redis.
- **Check** — Use scripted failures and a controlled clock for retry timing. Run the browser flow, reload mid-send and reconcile unique jobs with provider records. Verify retries do not inflate totals. Record any failed check and the smallest reproduction.
- **Before stopping** — Keep the last working mock flow reproducible. Record the last passing revision, test commands, CI status and first unresolved issue for day 6. No process needs to stay running. If a critical check remains red, reserve day 6 for core work and suspend bonuses.

### Days 4 and 5 — New Year break

No planned work, monitoring, approvals or scheduled checks. Assume zero availability. Day 6 starts from the saved day 3 state even if nobody opens the project during the break.

### Day 6 — Complete integration and close gaps

1. Restart from day 3 and rerun the smoke test. Address any failed reliability checks first.
2. Finish or recheck both Claude calls against the tested mock contract. Read optional `ANTHROPIC_API_KEY` server-side and include .env.example. Missing key selects mock. Tests always force mock. Surface real API errors explicitly.
3. Run a small evaluation set with expected and observed IDs, channel counts and content checks. Include boundary dates, no matches, unknown fields, wrong discounts and injection attempts. Label mock evidence as contract tests. Report live model quality only for documented real runs.
4. Complete dashboard states, character counts, SSE reconnect and authoritative reload. Reconcile accepted, pending, retrying, failed, skipped and unknown totals. Verify health and metrics endpoints without personal data or identifiers in labels. Manually edit a draft, interrupt a stream and inspect a failure.
5. **Check** — Run the complete keyless suite and review the diff. Update README, DECISIONS and CLAUDE.md with tested commands, trade-offs and limitations. Only use remaining time for bonuses if mandatory checks pass.

### Day 7 — Verify and submit

Freeze features. Use a fresh clone and empty volumes for the submission checks below. Fix release blockers, rerun affected checks and repeat the clean run after the last change. Finish documentation and session review before sending the public repository link. Keep this day free of planned feature development.

## Bonus priorities and cut order

Release packaging is outside the case and deferred. Keep CI early because it reruns the same local checks throughout development. If setup slipped, retry on day 6 after core checks. Add only bonuses that can be tested before the feature freeze.

| Drop first to last | Optional work | Dependency and evidence |
| --- | --- | --- |
| 1 | A/B variants | Deferred unless all higher priorities fit. Verify variant assignment, approval and separate totals. |
| 2 | Recipient language | Requires stable editing and approval. Preview Turkish and English, define fallback and verify discounts, placeholders and limits. |
| 3 | Scheduled sending | Reuse persisted job eligibility times. Display the time zone, store UTC and test before/at due time, restart and consent withdrawal. |
| 4 | CI pipeline | Keep a working pipeline. If blocked, document the gap and retain the identical local Docker suite. |

Never cut mandatory tests, session review or the clean installation check to keep a bonus.

## Human review and submission

- For each change, state the expected outcome, inspect the diff, run the check personally and report actual findings in your own words. Ask for alternatives only where a real decision exists. Do not manufacture disagreements or evidence.
- Make small, meaningful commits. Never squash, rebase away history or force push. Keep README.md, DECISIONS.md and a tracked project-specific CLAUDE.md accurate as commands and rules become real. Preserve an honest limitations section.
- Keep original sessions privately from the first planning conversation onward. Commit case-related Claude Code raw JSONL including tool results, plus ChatGPT exports or share links and other AI records under ai-sessions/. A Claude Code /export alone is insufficient. In ai-sessions/README.md disclose tool purpose, prompt assistance and any unshareable session with its reason.
- Mask secrets and personal information before the first commit of any record. Never publish an unreviewed personal chat link. Preserve the rest of the original record. Include work through the last change, then verify the final checkout.
- From a fresh clone run `docker compose up` without .env and `make test` without API access. Verify docs, exact commands and public repository visibility. Reply All with the repository link and keep it public through review.
