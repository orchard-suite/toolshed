SHELL := /bin/bash
VERSION := $(shell cut -d' ' -f1 VERSION)
IMAGE := ghcr.io/orchard-suite/toolshed
BRANCH ?=

.DEFAULT_GOAL := install
.PHONY: install check run docker land

# Builds and installs the command.
install:
	go install -ldflags "-X main.version=$(VERSION)" ./cmd/toolshed

# Everything that must pass before a commit lands: formatting, vet, the
# tests of the service and of the reader module (the store's on a
# throwaway Postgres), the definition against the routes, the example
# shed file, the file-size gate, and the chart.
check:
	@test -z "$$(gofmt -l cmd internal migrations reader)" || { gofmt -l cmd internal migrations reader; echo "gofmt: the files above need formatting" >&2; exit 1; }
	go vet ./...
	go test ./...
	cd reader && go vet ./... && GOOS=windows go vet ./... && go test ./...
	go run ./cmd/toolshed shed check examples/shed.yaml
	scripts/check-file-sizes.sh
	helm lint deploy/helm/toolshed --set database.existingSecret=check >/dev/null

# Runs the hub on this machine against the Postgres in DATABASE_URL, with
# the example shed and no device door.
run:
	TOOLSHED_SHED_FILE=examples/shed.yaml go run ./cmd/toolshed serve

# The image, for linux/amd64.
docker:
	docker build --platform linux/amd64 -t $(IMAGE):$(VERSION) .

# Land the commits on main: release-damnit runs the config's check on the
# tree that lands and signs its proof.
land:
	release-damnit land $(BRANCH)
