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

.PHONY: linux
# All commands for linux/amd64 (PACE nodes), in bin/linux_amd64.
linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/linux_amd64/ ./cmd/...
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -c -trimpath -o bin/linux_amd64/conformance.test ./internal/conformance

.PHONY: sandboxd-linux image
sandboxd-linux:
	for a in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$$a go build -trimpath -ldflags="-s -w" -o bin/linux_$$a/sandboxd ./cmd/sandboxd; done
image: sandboxd-linux
	docker build -t asi-sandbox:dev -f images/sandbox/Dockerfile .

.PHONY: generate envtest
# Deepcopy functions and the SandboxPool CRD from api/k8s (controller-gen via go run).
generate:
	go run sigs.k8s.io/controller-tools/cmd/controller-gen@v0.20.0 object paths=./api/k8s/... crd output:crd:artifacts:config=deploy/k8s/crd
# Downloads kube-apiserver and etcd for the envtest controller tests and prints
# the directory; run tests with KUBEBUILDER_ASSETS=$$(make -s envtest).
envtest:
	@go run sigs.k8s.io/controller-runtime/tools/setup-envtest@release-0.25 use -p path --bin-dir $(HOME)/.local/share/asi-envtest

.PHONY: control-linux control-image
# The control-plane commands for linux/arm64 and linux/amd64 (the Kubernetes image).
control-linux:
	for a in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH=$$a go build -trimpath -ldflags="-s -w" -o bin/linux_$$a/control/ ./cmd/asi-api ./cmd/asi-scheduler ./cmd/asi-worker ./cmd/asi-poolmgr ./cmd/asi-k8s-controller ./cmd/asi-k8s-jobs; done
control-image: control-linux
	docker build -t asi-control:dev -f images/control/Dockerfile .
