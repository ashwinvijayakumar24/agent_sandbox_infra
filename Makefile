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
