.PHONY: test test-unit test-fuzz coverage race vet lint build check fmt

# Root models/services/handlers/rmm are unchanged reference code from another module
# (and RMM is unused; Migration Execution uses Rsync + Terraform + StarWind).
PACKAGES := ./cmd/... ./internal/... ./orchestration/...

test:
	go test $(PACKAGES)

test-unit:
	go test $(PACKAGES)
	cd profile-mapping && go test ./...

test-fuzz:
	go test -run '^$$' -fuzz FuzzImportInventory -fuzztime 30s ./internal/discovery/
	go test -run '^$$' -fuzz FuzzEnvelopeDecode -fuzztime 30s ./internal/stageagent/
	go test -run '^$$' -fuzz FuzzRequestDecode -fuzztime 30s ./internal/api/

coverage:
	go test -coverprofile=coverage.out $(PACKAGES)
	go tool cover -func=coverage.out

race:
	CGO_ENABLED=1 go test -race $(PACKAGES)

vet:
	go vet $(PACKAGES)

lint:
	golangci-lint run $(PACKAGES)

build:
	go build $(PACKAGES)

check: test-unit race vet lint build

fmt:
	gofmt -w cmd internal orchestration
