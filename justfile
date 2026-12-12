set positional-arguments

default:
    @just --list

# Formatting, static analysis, tests, and race detection.
check: quality test race

quality: fmt-check tidy-check vet lint

build *args:
    go build "$@" ./...

test *args:
    go test "$@" ./...

race *args:
    go test -race "$@" ./...

coverage *args:
    go test -cover "$@" ./...

vet *args:
    go vet "$@" ./...

# Development tools have their own Go version and dependency graph.
lint *args:
    go tool -modfile=tools/golangci-lint/go.mod golangci-lint run "$@" ./...

fmt:
    "$(go -C tools tool -n goimports)" -w .

fmt-check:
    #!/usr/bin/env sh
    set -eu
    unformatted=$("$(go -C tools tool -n goimports)" -l .)
    if [ -n "$unformatted" ]; then
        printf '%s\n' "$unformatted"
        exit 1
    fi

tidy:
    go mod tidy
    go -C tools mod tidy
    go -C tools/golangci-lint mod tidy

tidy-check:
    go mod tidy -diff
    go -C tools mod tidy -diff
    go -C tools/golangci-lint mod tidy -diff

govulncheck *args:
    "$(go -C tools tool -n govulncheck)" "$@" ./...

fuzz target='FuzzParse' duration='30s' parallel='4':
    go test -run '^$' -fuzz "^${1}$" -fuzztime "$2" -parallel "$3" .
