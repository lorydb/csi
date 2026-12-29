TMPDIR ?= /home/victor/tmp-unify-build
export TMPDIR GOTMPDIR=$(TMPDIR)

.PHONY: build test verify
build:
	go build -o bin/csi-controller ./cmd/controller
	go build -o bin/csi-node ./cmd/node

test:
	go test ./...

verify:
	./hack/verify-no-binaries.sh --all
	go build ./...
