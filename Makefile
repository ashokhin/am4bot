GOVERSION	:= $(shell go env GOVERSION)
GOARCH		:= $(shell go env GOARCH)
GOOS		:= $(shell go env GOOS)

BIN_DIR		?= $(shell pwd)/bin/
EXEC_EXT	?= $(shell go env GOEXE)

AMBOT_BIN		:= ambot$(EXEC_EXT)

export APP_BRANCH		?= $(shell git describe --all --contains --dirty HEAD)
export APP_VERSION		?= $(shell basename ${APP_BRANCH})
export APP_REVISION		?= $(shell git rev-parse HEAD)
export APP_USER			?= $(shell id -u --name)
export APP_HOST			?= $(shell hostname)
export APP_BUILD_DATE	?= $(shell date -u '+%Y-%m-%dT%H:%M:%S,%N%:z')

RELEASE_DIR		:= ambot-release

#$(error GOOS env variable is missing "$(GOOS)")

ifeq ($(GOOS),windows)
	ARCHIVE_CMD ?= zip -vjr ../${RELEASE_NAME}.zip *
else ifeq ($(GOOS),linux)
	ARCHIVE_CMD ?= tar -cvzf ../${RELEASE_NAME}.tar.gz *
else ifeq ($(GOOS),)
	ARCHIVE_CMD := ""
$(error GOOS env variable is missing)
else
	ARCHIVE_CMD := ""
$(error OS is unsupported)
endif

.PHONY: all clean format vet lint test test-integration test-chain build release
all: clean format vet lint test build

clean:
	@echo ">> removing build artifacts"
	@rm -rf $(BIN_DIR)

format:
	@echo ">> formatting code"
	@go fmt ./...

vet:
	@echo ">> vetting code"
	@go vet ./...

lint:
	@echo ">> linting code"
	@if ! command -v golangci-lint >/dev/null 2>&1; then \
		echo "golangci-lint not found; install it with:"; \
		echo "  go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest"; \
		exit 1; \
	fi
	@golangci-lint run

test:
	@echo ">> testing code"
	@go test -race ./... -count=1

# Needs TEST_DATABASE_URL pointing at a scratch Postgres database; see the
# README's Development section.
# Only the packages that have integration tests: "test" covers the rest.
# -p 1 because they all reset the same database.
test-integration: INTEGRATION_PKGS = $(shell grep -rl --include='*_test.go' '^//go:build integration' ./cmd ./internal | xargs -n1 dirname | sort -u)
test-integration:
	@echo ">> running integration tests"
	@if [ -z "$${TEST_DATABASE_URL}" ]; then \
		echo "TEST_DATABASE_URL is not set; see the README's Development section"; \
		exit 1; \
	fi
	go test -tags integration -race -p 1 $(INTEGRATION_PKGS) -count=1

# One node from its creation to its deletion, in real containers on this
# machine's Docker, with a stand-in for the game. Needs TEST_DATABASE_URL too.
test-chain:
	@echo ">> running the whole-chain test"
	@if [ -z "$${TEST_DATABASE_URL}" ]; then \
		echo "TEST_DATABASE_URL is not set; see the README's Development section"; \
		exit 1; \
	fi
	docker build -t am4bot-chain-test:built .
	AM4BOT_TEST_IMAGE=am4bot-chain-test:built go test -tags chain ./cmd/orchestrator -run TestChain -count=1 -v -timeout 10m

build:
	@echo ">> building binaries"
	@mkdir -p $(BIN_DIR)
	@CGO_ENABLED=0 go build -v \
		-ldflags "-X github.com/prometheus/common/version.Version=${APP_VERSION} \
			-X github.com/prometheus/common/version.Branch=${APP_BRANCH} \
			-X github.com/prometheus/common/version.Revision=${APP_REVISION} \
			-X github.com/prometheus/common/version.BuildUser=${APP_USER}@${APP_HOST} \
			-X github.com/prometheus/common/version.BuildDate=${APP_BUILD_DATE} \
		" \
		-o $(BIN_DIR)$(AMBOT_BIN) ./cmd/ambot


release: all
	@echo ">> creating release"
	@if [ -z "${RELEASE_NAME}" ]; then \
		echo "The 'RELEASE_NAME' env variable is missing but required for creating release"; \
		exit 1; \
	fi
	@rm -rf ./$(RELEASE_DIR)
	@mkdir -p ./$(RELEASE_DIR)
	@cp $(BIN_DIR)$(AMBOT_BIN) LICENSE README.md ./$(RELEASE_DIR)
	@cd ./$(RELEASE_DIR) ; $(ARCHIVE_CMD)
	@cd ./$(RELEASE_DIR) ; ls -alh
	@rm -rf ./$(RELEASE_DIR)
