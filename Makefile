TEST_COMPOSE = docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml

.PHONY: test test-browser eval eval-live measure
# A test failure keeps its own exit code. A cleanup failure fails an otherwise passing run.
test:
	@cmp backend/internal/content/testdata/render.json web/tests/render.json # one set of rendering cases for Go and Vue
	$(TEST_COMPOSE) down -v --remove-orphans
	$(TEST_COMPOSE) build
	@$(TEST_COMPOSE) run --rm test; status=$$?; \
	if [ $$status -ne 0 ]; then $(TEST_COMPOSE) logs --tail=50; fi; \
	$(TEST_COMPOSE) down -v --remove-orphans; cleanup=$$?; \
	if [ $$cleanup -ne 0 ]; then echo "test cleanup failed with exit code $$cleanup" >&2; fi; \
	if [ $$status -ne 0 ]; then exit $$status; fi; \
	exit $$cleanup

# Addresses, reloads, approval recovery and accessibility in Chromium. The first build
# downloads a browser image of about 450 MB, so this is not part of `make test`.
test-browser:
	$(TEST_COMPOSE) --profile browser down -v --remove-orphans
	$(TEST_COMPOSE) --profile browser build
	@$(TEST_COMPOSE) run --rm browser; status=$$?; \
	$(TEST_COMPOSE) --profile browser down -v --remove-orphans; exit $$status

# Briefs, copy rules and the Claude adapter against a simulated API. No key, no outside
# network. Also part of `make test`. This only prints the summary and the failures.
EVAL = go test -count=1 -v -timeout 60m -run "$$1" ./smoke > /tmp/eval; s=$$?; grep -vE "^ *(=== |--- PASS)|^(time=|[0-9]{4}/)" /tmp/eval; exit $$s
eval:
	$(TEST_COMPOSE) down -v --remove-orphans
	$(TEST_COMPOSE) build migrate test
	@$(TEST_COMPOSE) up -d --wait postgres && $(TEST_COMPOSE) run --rm migrate && \
	$(TEST_COMPOSE) run --rm --no-deps test sh -c '$(EVAL)' sh '^TestEvaluation$$'; status=$$?; \
	$(TEST_COMPOSE) down -v --remove-orphans; exit $$status

# Sends the same briefs to the real Claude API. This costs money and has never been run.
# Nothing else starts it: it needs a key in the shell and LIVE_EVAL=spend-credits.
LIVE_COMPOSE = $(TEST_COMPOSE) -f compose.live.yaml
eval-live:
	@if [ "$(LIVE_EVAL)" != spend-credits ] || [ -z "$$ANTHROPIC_API_KEY" ]; then \
	echo "This calls the paid Claude API. Export ANTHROPIC_API_KEY and run: make eval-live LIVE_EVAL=spend-credits" >&2; exit 2; fi
	$(TEST_COMPOSE) down -v --remove-orphans
	$(TEST_COMPOSE) build migrate test
	@$(TEST_COMPOSE) up -d --wait postgres && $(TEST_COMPOSE) run --rm migrate && \
	LIVE_EVAL=$(LIVE_EVAL) $(LIVE_COMPOSE) run --rm --no-deps test sh -c '$(EVAL)' sh '^TestLiveEvaluation$$'; status=$$?; \
	$(TEST_COMPOSE) down -v --remove-orphans; exit $$status

# Measures send rates with 1 to 6 workers, normal and with stalls. Takes about five minutes.
measure:
	$(TEST_COMPOSE) down -v --remove-orphans
	$(TEST_COMPOSE) build
	@MEASURE=1 $(TEST_COMPOSE) run --rm test go test -count=1 -v -timeout 9m -run TestMeasureRates ./smoke; status=$$?; \
	$(TEST_COMPOSE) down -v --remove-orphans; exit $$status
