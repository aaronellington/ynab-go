.PHONY: full clean lint lint-go fix fix-go test test-go build build-go watch docs-go

SHELL=/bin/bash -o pipefail
$(shell git config core.hooksPath ops/git-hooks)
GO_PATH := $(shell go env GOPATH 2> /dev/null)
PATH := /usr/local/bin:$(GO_PATH)/bin:$(PATH)

full: clean lint test build

## Clean the project of temporary files
clean:
	git clean -Xdff --exclude="!.env" --exclude="!.env.local" --exclude="!.env.*.local"

## Lint the project
lint: lint-go

lint-go:
	@go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0
	go mod tidy
	golangci-lint run ./...
	cd mcp && go mod tidy && golangci-lint run ./...

## Fix the project
fix: fix-go

fix-go:
	go mod tidy
	cd mcp && go mod tidy
	gofmt -s -w .

## Test the project
test: test-go

test-go:
	@go install github.com/boumenot/gocover-cobertura@latest
	@mkdir -p .config/tmp/coverage/go/
	go test -cover -coverprofile .config/tmp/coverage/go/profile.txt ./...
	@go tool cover -func .config/tmp/coverage/go/profile.txt | awk '/^total/{print $$1 " " $$3}'
	@go tool cover -html .config/tmp/coverage/go/profile.txt -o .config/tmp/coverage/go/coverage.html
	@gocover-cobertura < .config/tmp/coverage/go/profile.txt > .config/tmp/coverage/go/cobertura-coverage.xml
	cd mcp && go test -race -cover ./...

## Build the project
build: build-go

build-go:
	cd mcp && CGO_ENABLED=0 go build -o ../.config/tmp/mcp-for-ynab .

## Watch the project
watch:

## Run the docs server for the project
docs-go:
	@go install golang.org/x/tools/cmd/godoc@latest
	@echo "listening on http://127.0.0.1:6060/pkg/github.com/aaronellington/ynab-go"
	@godoc -http=127.0.0.1:6060
