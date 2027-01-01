PROJECT := virgin-media-hub-exporter
REVISION := $(shell git rev-parse --short HEAD)
IMAGE ?= ghcr.io/nuclearredeye/$(PROJECT)
CHANNEL ?= main
ARCHES ?= amd64 arm64
PORT ?= 10069

GO := mise exec -- go
GOFMT := mise exec -- gofmt
COMMA := ,
EMPTY :=
SPACE := $(EMPTY) $(EMPTY)
PLATFORMS := $(subst $(SPACE),$(COMMA),$(addprefix linux/,$(ARCHES)))
HOST_ARCH := $(shell docker version --format '{{.Server.Arch}}')

# Runs with the same restrictions the cluster will impose.
DOCKER_RUN := docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges --publish $(PORT):10069

# Targets that don't result in output of the same name.
.PHONY: binaries \
        build \
        test \
        start \
        publish

# When no target is specified, the default target to run.
.DEFAULT_GOAL := start

# Target that cross-compiles a static binary per architecture into dist/.
binaries:
	@echo "Compiling $(PROJECT) for $(ARCHES)..."
	@for arch in $(ARCHES); do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build -trimpath -ldflags='-s -w' \
			-o dist/linux-$$arch/$(PROJECT) . || exit 1; \
	done

# Target that builds the image for this machine.
build:
	@$(MAKE) --no-print-directory binaries ARCHES=$(HOST_ARCH)
	@echo "Building $(PROJECT):local..."
	@docker buildx build --load --tag $(PROJECT):local .

# Target that runs the Go checks (formatting, vet, tests with the race detector), then checks the image serves its metrics.
test:
	@echo "Testing $(PROJECT)..."
	@unformatted=$$($(GOFMT) -l .); if [ -n "$$unformatted" ]; then \
		echo "Not gofmt-formatted:"; echo "$$unformatted"; exit 1; \
	fi
	@$(GO) vet ./...
	@$(GO) test -race ./...
	@$(MAKE) --no-print-directory build
	@trap 'docker stop $(PROJECT)-test > /dev/null 2>&1' EXIT INT TERM; set -e; \
	$(DOCKER_RUN) --detach --name $(PROJECT)-test $(PROJECT):local > /dev/null; \
	curl --silent --show-error --fail --retry 5 --retry-all-errors --retry-delay 1 \
		--output /dev/null http://localhost:$(PORT)/metrics

# Target that builds and runs the exporter locally.
start: build
	@echo "Starting '$(PROJECT)' on 'http://localhost:$(PORT)'..."
	@$(DOCKER_RUN) $(PROJECT):local

# Target that builds the image for every platform and pushes it, after a docker login.
publish: binaries
	@echo "Publishing $(IMAGE):$(CHANNEL) and $(IMAGE):sha-$(REVISION)..."
	@docker buildx build --platform $(PLATFORMS) --push \
		--tag $(IMAGE):$(CHANNEL) --tag $(IMAGE):sha-$(REVISION) \
		--label org.opencontainers.image.source=https://github.com/NuclearRedeye/$(PROJECT) .
