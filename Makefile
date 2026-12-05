.PHONY: all build test test-short fmt fmt-check vet lint check clean

all: check build

build:
	go build -o agm ./cmd/agm
	go build -o agm-studio ./cmd/agm-studio

test:
	go test -race -timeout 30m ./...

test-short:
	go test -short -timeout 10m ./...

fmt:
	gofmt -w .

fmt-check:
	@files=$$(gofmt -l .) || exit $$?; if [ -n "$$files" ]; then echo "gofmt needed:"; echo "$$files"; exit 1; fi

vet:
	go vet ./...

# What CI runs on every push and pull request, before the Studio build and its browser check (see CONTRIBUTING.md).
# golangci-lint with the rules in .golangci.yml; a separate binary (pacman -S golangci-lint).
lint:
	golangci-lint run ./...

check: fmt-check vet test

clean:
	rm -f agm agm-studio

.PHONY: studio
studio:
	cd studio && npm ci && npm test && npm run build
