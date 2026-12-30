TEST_COMPOSE = docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml

.PHONY: test test-browser measure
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

# Measures send rates with 1 to 6 workers, normal and with stalls. Takes about five minutes.
measure:
	$(TEST_COMPOSE) down -v --remove-orphans
	$(TEST_COMPOSE) build
	@MEASURE=1 $(TEST_COMPOSE) run --rm test go test -count=1 -v -timeout 9m -run TestMeasureRates ./smoke; status=$$?; \
	$(TEST_COMPOSE) down -v --remove-orphans; exit $$status
