.PHONY: check check-format hooks

# hooks points git at the repository's tracked hooks in .githooks.
hooks:
	git config core.hooksPath .githooks

check-format:
	@files=$$(gofmt -l .) && test -z "$$files" || { \
		printf 'gofmt check failed\n%s\n' "$$files"; exit 1; \
	}

# check runs every required verification from docs/engineering.md.
check: check-format
	go vet ./...
	go test ./...
	@scripts/test/commit-msg.sh
	@scripts/test/issue-scripts.sh
	@scripts/test/ticket-lint.sh
	@scripts/test/publish-tickets.sh
	@scripts/test/edit-issue-body.sh
	@scripts/test/fixture-lint.sh
	@scripts/test/log-survey.sh
	@scripts/test/log-survey-where.sh
	@scripts/test/log-survey-log.sh
	@scripts/test/log-survey-link.sh
