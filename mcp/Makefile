VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: run test vet build docker-build

run:
	go run -ldflags "$(LDFLAGS)" .

test:
	go test ./...

vet:
	go vet ./...

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/panda-mcp .

docker-build:
	docker build --build-arg VERSION=$(VERSION) -t panda-mcp:$(VERSION) .
