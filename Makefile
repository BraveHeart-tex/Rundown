.PHONY: check hooks

# hooks points git at the repository's tracked hooks in .githooks.
hooks:
	git config core.hooksPath .githooks

# check runs every required verification from docs/engineering.md.
check:
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }
	go vet ./...
	go test ./...
	@scripts/test/issue-scripts.sh
	@scripts/test/ticket-lint.sh
	@scripts/test/publish-tickets.sh
	@scripts/test/edit-issue-body.sh
	@scripts/test/fixture-lint.sh
	@scripts/test/log-survey.sh
	@scripts/test/log-survey-where.sh
