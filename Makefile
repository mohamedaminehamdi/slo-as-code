PROM_IMAGE := prom/prometheus:v2.55.1
LINT_IMAGE := golangci/golangci-lint:v1.62.2
VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
OUT        ?= out

.PHONY: all build test vet lint golden examples promtool ci clean

all: vet test build

build: ## Build bin/slogen
	go build -ldflags "-X main.version=$(VERSION)" -o bin/slogen ./cmd/slogen

test:
	go test -race ./...

vet:
	go vet ./...

lint: ## Run golangci-lint in docker, no local install needed
	docker run --rm -v "$(CURDIR):/app" -w /app $(LINT_IMAGE) golangci-lint run ./...

golden: ## Rewrite golden files after an intentional output change
	go test ./internal/generate -update

examples: ## Render the example specs into $(OUT)/
	go run ./cmd/slogen generate -f examples -o $(OUT)

promtool: examples ## Check rendered rules and run the alert unit tests with promtool
	cd $(OUT) && docker run --rm -v "$$PWD:/w" -w /w --entrypoint promtool $(PROM_IMAGE) check rules --lint-fatal rules/*.yaml
	docker run --rm -v "$(CURDIR):/w" -w /w --entrypoint promtool $(PROM_IMAGE) test rules internal/generate/testdata/checkout-api.promtool.yaml

ci: vet test lint promtool

clean:
	rm -rf bin $(OUT)
