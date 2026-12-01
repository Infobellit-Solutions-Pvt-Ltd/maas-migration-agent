.PHONY: test race vet lint build check fmt

# Root models/services/handlers/rmm are unchanged reference code from another module.
PACKAGES := ./cmd/... ./internal/...

test:
	go test $(PACKAGES)

race:
	CGO_ENABLED=1 go test -race $(PACKAGES)

vet:
	go vet $(PACKAGES)

lint:
	golangci-lint run $(PACKAGES)

build:
	go build $(PACKAGES)

check: test race vet lint build

fmt:
	gofmt -w cmd internal
