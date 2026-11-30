set positional-arguments

golangci_lint_version := "v2.15.0"
govulncheck_version := "v1.10.0"

default:
    just --list

# Install this clone's git hooks: commit messages must be Conventional Commits.
hooks:
    git config core.hooksPath .githooks
    @echo "Installed .githooks (commit-msg)."

build:
    mkdir -p bin
    go build -trimpath -o bin/cake-suggest ./cmd/cake-suggest

version-check: build
    ./bin/cake-suggest -version | grep -q '^revision '

install:
    go install -trimpath ./cmd/cake-suggest

test:
    go test ./...

test-race:
    go test -race ./...

fmt:
    gofmt -w .

fmt-check:
    test -z "$(gofmt -l .)"

vet:
    go vet ./...

lint:
    go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@{{ golangci_lint_version }} run

vuln:
    go run golang.org/x/vuln/cmd/govulncheck@{{ govulncheck_version }} ./...

release-check:
    goreleaser check
    goreleaser release --snapshot --clean --skip publish

ci: fmt-check vet lint test vuln build version-check
