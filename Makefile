MODULE := github.com/mgfan1/gophkeeper
GOLANGCI_LINT_VERSION := v2.16.0
MOCKERY_VERSION := v2.53.6

PROTOC ?= protoc
STATICTEST ?= statictest
EXITCHECK ?= exitcheck
GODOCCHECK ?= godoccheck
COVERTEST ?=

GO_IMAGE := golang:1.26
DOCKER_GO := docker run --rm -v gomodcache:/go/pkg/mod -v gobuildcache:/root/.cache/go-build
DOCKER_DSN := $(subst @localhost:,@host.docker.internal:,$(subst @127.0.0.1:,@host.docker.internal:,$(TEST_DATABASE_DSN)))

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null)
DATE := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null)
LDFLAGS := -X $(MODULE)/internal/buildinfo.Version=$(VERSION) \
	-X $(MODULE)/internal/buildinfo.Date=$(DATE) \
	-X $(MODULE)/internal/buildinfo.Commit=$(COMMIT)

CLIENT_TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

export MSYS_NO_PATHCONV := 1

.PHONY: proto mocks build build-all test lint check cover test-race certs up down

proto:
	cd internal/proto && "$(PROTOC)" --go_out=. --go_opt=paths=source_relative --go_opt=default_api_level=API_OPAQUE \
		--go-grpc_out=. --go-grpc_opt=paths=source_relative --go-grpc_opt=require_unimplemented_servers=false \
		gophkeeper.proto

mocks:
	go run github.com/vektra/mockery/v2@$(MOCKERY_VERSION)

build:
	go build -ldflags "$(LDFLAGS)" -o dist/ ./cmd/gophkeeper ./cmd/server

certs:
	go run ./cmd/certgen -out certs

up:
	VERSION="$(VERSION)" DATE="$(DATE)" COMMIT="$(COMMIT)" docker compose up -d --build

down:
	docker compose down

build-all:
	@for target in $(CLIENT_TARGETS); do \
		os=$${target%/*}; arch=$${target#*/}; ext=; \
		if [ "$$os" = windows ]; then ext=.exe; fi; \
		echo "dist/gophkeeper-$$os-$$arch$$ext"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -ldflags "$(LDFLAGS)" \
			-o "dist/gophkeeper-$$os-$$arch$$ext" ./cmd/gophkeeper || exit 1; \
	done

test:
	go test ./...

lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...
	@command -v "$(STATICTEST)" >/dev/null 2>&1 || { \
		echo "statictest not found: download it from the go-autotests release and set STATICTEST to its path" >&2; exit 1; }
	go vet -vettool="$(STATICTEST)" ./...
	@bad=$$(git ls-files -- '*.go' | while read -r f; do \
		if [ -n "$$(git show ":$$f" | gofmt -l)" ]; then echo "$$f"; fi; \
	done); \
	if [ -n "$$bad" ]; then echo "gofmt: not formatted: $$bad" >&2; exit 1; fi
	@rm -rf .tmp/lint && mkdir -p .tmp/lint && \
	git archive "$$(git write-tree)" | tar -x -C .tmp/lint && \
	(cd .tmp/lint && go mod tidy -diff); rc=$$?; rm -rf .tmp/lint; exit $$rc
	@! git grep --cached -n 'failed to' -- '*.go' || { \
		echo "lint: wrap errors without \"failed to\"" >&2; exit 1; }
	@! git grep --cached -n 'InsecureSkipVerify' -- '*.go' || { \
		echo "lint: certificate verification must stay on" >&2; exit 1; }
	@! git grep --cached -nE 'slog\.(SetDefault|Default|Debug|Info|Warn|Error)\(' -- '*.go' ':!*_test.go' || { \
		echo "lint: global slog call, pass the logger through constructors" >&2; exit 1; }
	@bad=$$(git grep --cached -l 'time\.Sleep' -- '*_test.go' | while read -r f; do \
		git show ":$$f" | grep -q '"testing/synctest"' || echo "$$f"; \
	done); \
	if [ -n "$$bad" ]; then echo "lint: time.Sleep without testing/synctest in $$bad" >&2; exit 1; fi
	@bad=$$(git grep --cached -lE '^[[:space:]]*//' -- '*_test.go' | while read -r f; do \
		git show ":$$f" | head -n 3 | grep -qE '^// Code generated .* DO NOT EDIT\.$$' && continue; \
		git show ":$$f" | grep -nE '^[[:space:]]*//' | grep -vE '^[0-9]+:[[:space:]]*//(go:|nolint)' | sed "s|^|$$f:|"; \
	done); \
	if [ -n "$$bad" ]; then echo "lint: comments in tests:" >&2; echo "$$bad" >&2; exit 1; fi
	@command -v "$(EXITCHECK)" >/dev/null 2>&1 || { \
		echo "exitcheck not found: set EXITCHECK to its path or skip the check with EXITCHECK=true" >&2; exit 1; }
	"$(EXITCHECK)" -test=false ./...
	@command -v "$(GODOCCHECK)" >/dev/null 2>&1 || { \
		echo "godoccheck not found: set GODOCCHECK to its path or skip the check with GODOCCHECK=true" >&2; exit 1; }
	"$(GODOCCHECK)" .

check:
	go build ./...
	go vet ./...
	@$(MAKE) --no-print-directory lint
	go test ./...

cover:
	@test -n "$(COVERTEST)" || { \
		echo "covertest not found: set COVERTEST to the linux binary from the go-autotests v0.13.9 release" >&2; exit 1; }
	@rm -rf .tmp/cover && mkdir -p .tmp/cover && git archive "$$(git write-tree)" | tar -x -C .tmp/cover
	@rc=0; \
	echo "coverage without the database"; \
	$(DOCKER_GO) -v "$(CURDIR)/.tmp/cover":/src -w /src -v "$(COVERTEST)":/usr/local/bin/covertest:ro \
		$(GO_IMAGE) sh -c "go mod download && covertest -test.v -test.run='^TestCoverage70$$'" || rc=1; \
	if [ -n "$(DOCKER_DSN)" ]; then \
		echo "coverage with the database"; \
		$(DOCKER_GO) --add-host=host.docker.internal:host-gateway -e TEST_DATABASE_DSN="$(DOCKER_DSN)" \
			-v "$(CURDIR)/.tmp/cover":/src -w /src -v "$(COVERTEST)":/usr/local/bin/covertest:ro \
			$(GO_IMAGE) sh -c "go mod download && covertest -test.v -test.run='^TestCoverage80$$'" || rc=1; \
	else \
		echo "TEST_DATABASE_DSN is empty: coverage with the database skipped"; \
	fi; \
	rm -rf .tmp/cover; exit $$rc

test-race:
	@test -n "$(DOCKER_DSN)" || { echo "set TEST_DATABASE_DSN: the race run needs the database" >&2; exit 1; }
	@rm -rf .tmp/race && mkdir -p .tmp/race && git archive "$$(git write-tree)" | tar -x -C .tmp/race
	@$(DOCKER_GO) --add-host=host.docker.internal:host-gateway -e TEST_DATABASE_DSN="$(DOCKER_DSN)" \
		-v "$(CURDIR)/.tmp/race":/src -w /src $(GO_IMAGE) go test -race -shuffle=on -count=1 ./...; \
	rc=$$?; rm -rf .tmp/race; exit $$rc
