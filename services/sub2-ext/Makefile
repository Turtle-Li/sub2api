.PHONY: build test
build:
	go build -trimpath -o bin/sub2-ext ./cmd/sub2-ext

test:
	go test -race -count=1 ./...
