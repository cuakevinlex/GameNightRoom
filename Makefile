# Everything runs in Docker, so Go and Node don't need to be installed.
# The Go version comes from the Dockerfile's build image (golang:X-alpine), so
# the unit tests and the app build always agree, and a Dependabot bump of the
# Dockerfile is tested by both. The full (non-Alpine) image has the C toolchain
# that go test -race needs.
GO_IMAGE := $(shell sed -n 's/^FROM \(golang:[^ -]*\).*/\1/p' Dockerfile | head -n 1)
PORT ?= 8000

# This computer's address on the local network, so phones on the same Wi-Fi
# get a working join link / QR code. Inside Docker the app can't see it, so we
# pass it in. Override with: make run LAN_HOST=192.168.1.50
LAN_HOST ?= $(shell ip route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($$i=="src") {print $$(i+1); exit}}')
ifeq ($(strip $(LAN_HOST)),)
LAN_HOST := $(shell ipconfig getifaddr en0 2>/dev/null || ipconfig getifaddr en1 2>/dev/null)
endif

.PHONY: run test e2e check

# Rooms are saved to data/rooms.json (mounted into the container), so stopping
# and starting again picks up where the game left off. Delete it for a clean slate.
DATA_DIR ?= $(CURDIR)/data

run: ## build and run the app on http://localhost:8000 (and the Wi-Fi address it prints)
	mkdir -p "$(DATA_DIR)"
	docker build -t gamenight . && docker run --rm -p $(PORT):8000 -e LAN_HOST=$(LAN_HOST) -e PUBLIC_PORT=$(PORT) \
		-u "$$(id -u):$$(id -g)" -v "$(DATA_DIR)":/data -e STATE_FILE=/data/rooms.json gamenight

test: ## Go unit tests (with the race detector)
	docker run --rm -v "$(CURDIR)":/src -w /src -e GOFLAGS=-buildvcs=false $(GO_IMAGE) \
		sh -c 'test -z "$$(gofmt -l .)" || { echo "needs gofmt:"; gofmt -l .; exit 1; }; go vet ./... && go test -race -cover ./...'

e2e: ## browser end-to-end tests (Playwright)
	./e2e/run.sh

check: test e2e ## everything
