SHELL := /bin/sh

GO ?= go
BUILD := build
VERSION ?= 0.1.0
LDFLAGS := -s -w

ifeq ($(OS),Windows_NT)
PLUGIN_EXT := dll
else
UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
PLUGIN_EXT := dylib
else
PLUGIN_EXT := so
endif
endif

.PHONY: test vet build package clean

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

build:
	mkdir -p $(BUILD)
	CGO_ENABLED=1 $(GO) build -trimpath -buildmode=c-shared -ldflags "$(LDFLAGS)" -o $(BUILD)/vibe-cli-provider-plugin.$(PLUGIN_EXT) ./vibe
	CGO_ENABLED=1 $(GO) build -trimpath -buildmode=c-shared -ldflags "$(LDFLAGS)" -o $(BUILD)/cmdgo-provider-plugin.$(PLUGIN_EXT) ./cmdgo
	rm -f $(BUILD)/*.h

package: build
	python3 scripts/package_linux_release.py $(VERSION)

clean:
	rm -rf $(BUILD)
