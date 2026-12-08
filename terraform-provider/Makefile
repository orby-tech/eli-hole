# terraform-provider-elihole
VERSION ?= 0.1.0
OS_ARCH := $(shell go env GOOS)_$(shell go env GOARCH)
BINARY  := terraform-provider-elihole_v$(VERSION)
# Implicit local mirror searched by OpenTofu/Terraform without extra CLI config.
MIRROR  := $(HOME)/.terraform.d/plugins/registry.opentofu.org/orby/elihole/$(VERSION)/$(OS_ARCH)

.PHONY: build install fmt vet test testacc check

build:
	go build -ldflags "-X main.version=$(VERSION)" -o bin/$(BINARY) .

install: build
	mkdir -p $(MIRROR)
	cp bin/$(BINARY) $(MIRROR)/

fmt:
	gofmt -l -w .

vet:
	go vet ./...

# Unit tests only (acceptance tests skip without TF_ACC).
test:
	go test ./...

# Acceptance tests with OpenTofu. Against an in-process fake API by default;
# set ELIHOLE_ENDPOINT + ELIHOLE_API_KEY to run against a real instance.
testacc:
	TF_ACC=1 go test -count=1 -v ./...

# Everything CI should run: formatting, vet, unit + acceptance (fake API).
check:
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt needed: $$unformatted"; exit 1; fi
	go vet ./...
	TF_ACC=1 go test -count=1 ./...
