GOMOD = go mod
GOBUILD = go build -trimpath -v
GOTEST = go test -cover -race

ROOT = $(shell git rev-parse --show-toplevel)
BIN = dist/objdiff
CMD = "./cmd/objdiff"

THIRD_PARTY_LICENSES = NOTICE
README = README.md

.PHONY: $(BIN)
$(BIN):
	./bin/build.sh -o $@ $(CMD)

.PHONY: test
test:
	$(GOTEST) ./...

.PHONY: init
init:
	$(GOMOD) tidy -v

.PHONY: lint
lint: check-licenses check-readme vet golangci-lint

.PHONY: vet
vet:
	go vet ./...

ifdef DEVCONTAINER
GOLANGCI_LINT := golangci-lint
else
GOLANGCI_LINT := go tool golangci-lint
endif

.PHONY: golangci-lint
golangci-lint:
	$(GOLANGCI_LINT) config verify -v
	$(GOLANGCI_LINT) run

.PHONY: golden
golden:
	go test ./config -count 1 -run TestHelpMarkdownGolden -update
	go test ./cmd/objdiff -count 1 -run TestEndToEnd -update

.PHONY: bench
bench:
	cd config ; go test -bench . -count=6 | go tool benchstat -

.PHONY: $(README)
$(README):
	./bin/readme.sh > $@

.PHONY: check-readme-diff
check-readme-diff:
	@tmp=$$(mktemp); trap 'rm -f "$$tmp"' EXIT; ./bin/readme.sh > "$$tmp" && diff -u $(README) "$$tmp"

.PHONY: check-readme
check-readme: check-readme-diff

.PHONY: $(THIRD_PARTY_LICENSES)
$(THIRD_PARTY_LICENSES):
	./bin/license.sh report > $@

.PHONY: check-licenses-diff
check-licenses-diff:
	@tmp=$$(mktemp); trap 'rm -f "$$tmp"' EXIT; ./bin/license.sh report > "$$tmp" && diff -u $(THIRD_PARTY_LICENSES) "$$tmp"

.PHONY: check-licenses
check-licenses: check-licenses-diff
	./bin/license.sh check

.PHONY: check-actions-lock
check-actions-lock:
	gh actions-lock --verify

# .PHONY: generate
# generate:
# 	go generate ./...

# .PHONY: clean-generated
# clean-generated:
# 	find . -name "*_generated.go" -type f -delete
