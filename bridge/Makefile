.PHONY: build fmt check

build:
	go build -o agm-bridge ./cmd/agm-bridge

fmt:
	gofmt -w .

check:
	@files=$$(gofmt -l .) || exit $$?; if [ -n "$$files" ]; then echo "gofmt needed:"; echo "$$files"; exit 1; fi
	go vet ./...
	go test -race -timeout 30m ./...
