.PHONY: build generate test test-unit test-integration test-e2e test-ci-unit-other test-ci-service-shard test-ci-integration test-ci-verify-shards

VERSION ?= $(shell ./scripts/resolve-version.sh)
LDFLAGS ?= -s -w -X main.Version=$(VERSION)

build:
	CGO_ENABLED=0 go build -tags nodynamic -ldflags="$(LDFLAGS)" -trimpath -o bin/server ./cmd/server

generate:
	go generate ./ent
	go generate ./cmd/server

.PHONY: regen regen-check
regen: generate
	go build -o bin/server ./cmd/server
	rm -f -- "$$(git rev-parse --git-path fork-generated-needs-regen)"

regen-check: generate
	@status="$$(cd .. && git status --porcelain --untracked-files=all -- backend/ent backend/cmd/server/wire_gen.go)" && \
		test -z "$$status" || { printf '%s\n' 'Generated code is not clean; run make regen and include the generated changes.' "$$status" >&2; exit 1; }

test:
	go test ./...
	golangci-lint run ./...

test-unit:
	go test -tags=unit ./...

test-integration:
	go test -tags=integration ./...

# Fork CI helpers: preserve upstream test-unit / test-integration semantics while
# enabling deduplicated integration and sharded internal/service runs.
test-ci-unit-other:
	python3 ../scripts/fork/go_ci_test_runner.py --backend-dir . unit-other

test-ci-service-shard:
	python3 ../scripts/fork/go_ci_test_runner.py --backend-dir . service-shard --shard $(or $(SHARD),0) --total 4

test-ci-verify-shards:
	python3 ../scripts/fork/go_ci_test_runner.py --backend-dir . verify-shards

test-ci-integration:
	python3 ../scripts/fork/go_ci_test_runner.py --backend-dir . integration

test-e2e:
	./scripts/e2e-test.sh

test-e2e-local:
	go test -tags=e2e -v -timeout=300s ./internal/integration/...
