.PHONY: default build check lint lint-fix test vulncheck release clean

default: build

build:
	goreleaser build --clean --snapshot

custom-gcl: .custom-gcl.yml
	golangci-lint custom

lint: custom-gcl
	./custom-gcl run ./...

lint-fix: custom-gcl
	./custom-gcl run --fix ./...

test:
	go test -race -cover ./...

vulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

check: lint test vulncheck

release: check
	goreleaser release --clean

clean:
	rm -rf dist custom-gcl
