# Smart Campaign Composer | Insider One requirements

Sources are the [case brief](https://claude.ai/artifact/Vdtq1yNTx4buTo9A1jTvmj) and the accompanying recruitment email. This checklist paraphrases both. IDs support review. See [PLAN.md](PLAN.md) for engineering choices and checks. An unchecked item has no recorded sign-off yet.

## Product and AI

- [ ] R01 · Case and email — Deliver a working browser-to-provider flow within seven days. Use Go or PHP. The email allows frontend choice, while the case specifies Vue.js. Database, queue and libraries are open choices.
- [ ] R02 · Case — Use several thousand synthetic customers and a mock SMS/email service. Never send to real people.
- [ ] R03 · Case — Convert a marketer's natural-language brief into a Claude-generated audience rule and show the matching audience size. The example asks for a short, friendly 30% reminder for Istanbul customers who added to cart in the last 30 days without purchasing.
- [ ] R04 · Both — Treat the brief as untrusted input. Validate structured JSON on the backend. Never execute model output directly as SQL. Explain prompt injection handling.
- [ ] R05 · Case — Stream SMS and email drafts to the interface. Support preview, editing and explicit human approval before dispatch.
- [ ] R06 · Case — Support personalization such as `{{first_name}}`. Limit SMS to 160 characters and email subjects to 80.
- [ ] R07 · Email — Demonstrate how segment and content correctness are evaluated. A small brief set with expected outcomes is one suggested method.

## Delivery and reliability

- [ ] R08 · Both — Respect channel-specific consent and address withdrawal after approval.
- [ ] R09 · Both — Queue sends asynchronously. Limit each channel to 100 messages per second across workers.
- [ ] R10 · Both — Prevent duplicate delivery under repeated approvals, concurrent workers and retries. Address a lost response after provider acceptance.
- [ ] R11 · Both — Simulate intermittent failures, delays and HTTP 429. Design retries that honor Retry-After in seconds and HTTP-date forms.
- [ ] R12 · Case — Display live sending progress and expose metrics and health check endpoints.

## Reproducibility and submission

- [ ] R13 · Both — A clean checkout starts with `docker compose up`, including seed and mock provider, without an .env file. Include .env.example. Read optional ANTHROPIC_API_KEY from the environment and provide end-to-end mock LLM behavior without it.
- [ ] R14 · Both — `make test` must pass without keys or host development runtimes beyond Docker and the command launcher. Test the integrated flow, successful and negative cases, concurrency, consent, retries and limits.
- [ ] R15 · Both — Commit README.md with setup, architecture and limitations, DECISIONS.md with alternatives and rationale, and a tracked project-specific CLAUDE.md or AGENTS.md with current commands, architecture and rules.
- [ ] R16 · Email — Personally review changes and verify behavior. Preserve actual findings, decisions and corrections in the session history. Be prepared to explain the implementation.
- [ ] R17 · Both — Commit all relevant original AI sessions through the final change in ai-sessions/. Include Claude Code raw JSONL with tool results. An export alone is insufficient. Include Claude.ai links if used and links or exports for other tools. Disclose purposes and AI-assisted prompt drafting. Mask secrets and personal information only. Explain unavailable sessions in ai-sessions/README.md.
- [ ] R18 · Email — Make small meaningful commits. Preserve history without squashing, history-erasing rebases or force pushes.
- [ ] R19 · Email — Submit a public GitHub or GitLab repository link via Reply All. Keep it public until evaluation ends.

## Optional work

The case lists scheduled sending, A/B variants, recipient-language content and a CI pipeline. The email confirms all four are optional. Live Claude API testing is also optional. If performed, document it in README.md and provide evidence.

## Evaluation weights

LLM integration 25% · Architecture and decisions 20% · Backend reliability 20% · Frontend 20% · Testing and code quality 15%.
