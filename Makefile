TEST_COMPOSE = docker compose -p smart-campaign-test -f compose.yaml -f compose.test.yaml

.PHONY: test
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
