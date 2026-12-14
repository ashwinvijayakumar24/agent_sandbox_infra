.PHONY: build test lint smoke
build:
	go build -o bin/ ./cmd/...
test:
	go test -race -count=1 ./...
lint:
	go vet ./... && golangci-lint run
smoke: build
	./bin/asi-tracegen -n 200 -out /tmp/asi_synth.jsonl
	./bin/asi-replay --traces /tmp/asi_synth.jsonl --concurrency 8 --runs ""

.PHONY: sandboxd-linux image
sandboxd-linux:
	for a in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$$a go build -trimpath -ldflags="-s -w" -o bin/linux_$$a/sandboxd ./cmd/sandboxd; done
image: sandboxd-linux
	docker build -t asi-sandbox:dev -f images/sandbox/Dockerfile .
