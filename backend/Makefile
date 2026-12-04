.PHONY: build generate test test-unit test-integration test-e2e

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

test-e2e:
	./scripts/e2e-test.sh

test-e2e-local:
	go test -tags=e2e -v -timeout=300s ./internal/integration/...
