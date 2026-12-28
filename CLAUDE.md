# Smart Campaign Composer | Working instructions

The repository is in planning. No application, Compose stack, Makefile or CI run has been verified. Reading this file does not start implementation.

## Before changing anything

1. Run `git status --short --branch`. Preserve existing work. Read only the relevant IDs in [REQUIREMENTS.md](REQUIREMENTS.md), the requested stage in [PLAN.md](PLAN.md) and the corresponding rationale in [DECISIONS.md](DECISIONS.md).
2. If asked for analysis, stay read-only. For implementation, name the expected behavior and smallest check, then work on the requested slice only. Do not commit, push, deploy or rewrite history without explicit instructions. Preserve the case's original commit history.
3. Use synthetic data, a mock HTTP provider and keyless tests. Never contact real recipients. Keep credentials server-side. Do not print environment variables, read personal session archives or expose secrets in logs.

## Commands and evidence

| Purpose | Command | Availability |
| --- | --- | --- |
| Review changes | `git status --short`, `git diff`, `git diff --cached` | Available in Git. Inspect new untracked files separately. |
| Check whitespace | `git diff --check`, `git diff --cached --check` | Available in Git |
| Start stack | `docker compose up` | Target after Compose exists. Verify from a clean checkout without .env. |
| Run suite | `make test` | Target after Makefile exists. Run all test dependencies inside Docker, force mock mode and propagate failures. |

Update this table as commands become runnable. Document the direct Compose test command when implemented. Never invent passing results. Report what was run, actual outcomes, outstanding risks and how the developer can reproduce the check. Keep personal review separate from automated checks.

## Architecture and rules

- Vue 3 and TypeScript display previews and SSE progress. Go owns validation, approval and dispatch. API and worker share a codebase. PostgreSQL stores revisions, deliveries and channel timing. Use a separate mock HTTP provider.
- Treat briefs, generated JSON and names as untrusted. Validate rules before compiling parameterized queries. No model-generated SQL, recipient lists sent to the model, consent override or sending tools.
- Use separate targeting and drafting calls. Stop on ambiguous, invalid or empty targeting. Never approve partial output. Limit `{{first_name}}` to a greeting field. Show named and neutral previews and counts. Validate final Unicode code points in Go and Vue, with caps of 160 for SMS and 80 for email subjects.
- Approve one reviewed revision atomically with unique jobs. Freeze payloads. Recheck channel consent and relevant cart conditions immediately before every attempt. Never add recipients after approval.
- Follow D4–D6 for pacing, retries and uncertain results. Keep HTTP outside database transactions. Distinguish people, logical deliveries, attempts and provider acceptances. No invented dashboard counts.
- Keep original AI records private until reviewed. Only add case-related records to ai-sessions/ after masking credentials and personal information. Preserve tool results and disclose prompt assistance. Never bulk-stage this directory.

## Before handing back a change

Map checks to requirement IDs. Update documentation when behavior changes. Flag any unverified assumption. Do not introduce optional services or features to compensate for untested core behavior. Leave days 4 and 5 free of required work.
