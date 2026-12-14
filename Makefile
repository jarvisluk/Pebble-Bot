.PHONY: worktree-bootstrap ensure-web-deps clean-caches install-gc-agent web build desktop verify-wails app app-fast app-ui app-wails deploy-mac-mini deploy-predator serve chat status vet test test-fast check-i18n check-native check-web check-ui check-arch test-web e2e-remote ios-tunnel ios-sim android-tunnel android-native android-native-debug android-fast regress-sandbox regress-ui regress-collage regress-parallels provision-linux-vm version version-check version-sync version-plan bump release-prepare release-cli release-macos release-android release-ios release-checksums

VERSION ?= $(shell sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' version.json 2>/dev/null | head -n 1)
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell TZ=UTC0 git show -s --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_LDFLAGS = -X bot-hub/internal/protocol.AppVersion=$(VERSION) -X bot-hub/internal/protocol.BuildCommit=$(GIT_COMMIT) -X bot-hub/internal/protocol.BuildDate=$(BUILD_DATE)
GO_LDFLAGS ?= -s -w $(VERSION_LDFLAGS)
GO_TAGS ?= $(shell grep -v '^\#' scripts/go-build-tags.txt | grep -v '^$$' | paste -sd, -)
GO_TAG_FLAGS = $(if $(strip $(GO_TAGS)),-tags="$(GO_TAGS)")
APP_CONFIG ?= Release
UNIVERSAL ?= 0
DSYM ?= 0
WHOLE_MODULE ?= 0
XCODE_CAS_PATH ?=
PEBBLE_ABIS ?=
FAST_ABIS := $(or $(strip $(PEBBLE_ABIS)),arm64-v8a)
REBUILD_SIDECAR ?= 0
CODESIGN_RUNTIME ?= 0
AGENT_DESKTOP_VERSION ?= 1.0.2
AGENT_BROWSER_VERSION ?= 0.41.0
VERIFY_HELPER_VERSIONS ?= 0
FORCE_REBUILD ?= 0
PEBBLE_GO_JOBS ?= 6
AUTO_RELEASE_THRESHOLD ?= 30

worktree-bootstrap:
	./scripts/worktree-bootstrap.sh $(BOOTSTRAP_ARGS)

clean-caches:
	python3 scripts/build-gc.py $(GC_ARGS)

install-gc-agent:
	./scripts/install-build-gc-agent.sh $(GC_AGENT_ARGS)

ensure-web-deps:
	@set -e; \
	lock_hash=""; \
	if command -v shasum >/dev/null 2>&1; then \
		lock_hash=$$(shasum -a 256 web/package-lock.json | awk '{print $$1}'); \
	elif command -v sha256sum >/dev/null 2>&1; then \
		lock_hash=$$(sha256sum web/package-lock.json | awk '{print $$1}'); \
	fi; \
	stamp="web/node_modules/.pebble-lock.sha256"; \
	need_install=0; \
	if [ ! -d web/node_modules ] || [ ! -f web/node_modules/.package-lock.json ]; then \
		need_install=1; \
	elif [ -n "$$lock_hash" ] && [ -f "$$stamp" ] && [ "$$(cat "$$stamp" 2>/dev/null)" != "$$lock_hash" ]; then \
		need_install=1; \
	elif [ ! -f "$$stamp" ] && [ web/package-lock.json -nt web/node_modules/.package-lock.json ]; then \
		need_install=1; \
	fi; \
	if [ "$$need_install" = "1" ]; then \
		if [ ! -d web/node_modules ]; then \
			./scripts/worktree-bootstrap.sh --web-only; \
		fi; \
		if [ ! -d web/node_modules ] || [ ! -f web/node_modules/.package-lock.json ] || \
		   { [ -n "$$lock_hash" ] && [ -f "$$stamp" ] && [ "$$(cat "$$stamp" 2>/dev/null)" != "$$lock_hash" ]; } || \
		   { [ ! -f "$$stamp" ] && [ web/package-lock.json -nt web/node_modules/.package-lock.json ]; }; then \
			echo "web/node_modules missing or out of sync with web/package-lock.json; installing via 'cd web && npm ci'..." >&2; \
			(cd web && npm ci); \
		fi; \
	fi; \
	if [ -n "$$lock_hash" ] && [ -d web/node_modules ] && [ "$$(cat "$$stamp" 2>/dev/null)" != "$$lock_hash" ]; then \
		printf '%s\n' "$$lock_hash" > "$$stamp"; \
	fi

web:
	@set -e; \
	node_ver=$$(node -v 2>/dev/null || true); \
	key_file="build/.stamps/web-dist.key"; \
	if FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py fetch --namespace web-dist --git-path web --salt "node=$$node_ver" --output internal/web/dist --stamp build/.stamps/web-dist.stamp --sentinel index.html --key-out "$$key_file"; then \
		exit 0; \
	fi; \
	$(MAKE) ensure-web-deps; \
	(cd web && npm run build); \
	key=$$(cat "$$key_file" 2>/dev/null || true); \
	FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py store --namespace web-dist $${key:+--key "$$key"} --git-path web --salt "node=$$node_ver" --output internal/web/dist --stamp build/.stamps/web-dist.stamp --sentinel index.html --max-entries 3

BIN ?= bin/pebble

build:
	@set -e; \
	mkdir -p "$(dir $(BIN))"; \
	go_meta=$$(go env GOVERSION GOOS GOARCH CGO_ENABLED | tr '\n' '|'); \
	slug="$$(printf '%s' '$(BIN)' | tr '/ ' '__')"; \
	stamp="build/.stamps/go-pebble-$${slug}.stamp"; \
	key_file="build/.stamps/go-pebble-$${slug}.key"; \
	if ! FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py fetch --namespace go-pebble \
		--git-path cmd/pebble --git-path internal --git-path go.mod --git-path go.sum --git-path scripts/go-build-tags.txt \
		--extra-path internal/web/dist \
		--salt "go=$$go_meta" --salt "cgo_flags=$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}" --salt "tags=$(GO_TAGS)" --salt "ldflags=$(GO_LDFLAGS)" \
		--output "$(BIN)" --stamp "$$stamp" --executable --key-out "$$key_file"; then \
		nice -n 10 go build -p "$(PEBBLE_GO_JOBS)" -trimpath $(GO_TAG_FLAGS) -ldflags="$(GO_LDFLAGS)" -o "$(BIN)" ./cmd/pebble; \
		key=$$(cat "$$key_file" 2>/dev/null || true); \
		FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py store --namespace go-pebble \
			$${key:+--key "$$key"} \
			--git-path cmd/pebble --git-path internal --git-path go.mod --git-path go.sum --git-path scripts/go-build-tags.txt \
			--extra-path internal/web/dist \
			--salt "go=$$go_meta" --salt "cgo_flags=$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}" --salt "tags=$(GO_TAGS)" --salt "ldflags=$(GO_LDFLAGS)" \
			--output "$(BIN)" --stamp "$$stamp" --max-entries 3; \
	fi; \
	if [ "$(BIN)" = "bin/pebble" ]; then ln -sf pebble bin/bot-hub; fi

desktop:
	go build -trimpath $(GO_TAG_FLAGS) -ldflags="$(GO_LDFLAGS)" -o bin/bot-hub-desktop ./cmd/bot-hub-desktop

verify-wails:
	@if [ -x ./scripts/verify-wails.sh ]; then \
		./scripts/verify-wails.sh; \
	else \
		set -e; \
		tags="$(GO_TAGS)"; \
		if [ "$$(uname -s)" = "Linux" ] && ! pkg-config --exists gtk4 webkitgtk-6.0 2>/dev/null; then \
			case ",$$tags," in \
				*,purego,*) ;; \
				*) if [ -n "$$tags" ]; then tags="$$tags,purego"; else tags="purego"; fi ;; \
			esac; \
		fi; \
		tmp=$$(mktemp -d); \
		trap 'rm -rf "$$tmp"' EXIT; \
		if [ -n "$$tags" ]; then \
			go test -tags="$$tags" -v ./cmd/bot-hub-desktop; \
			go build -trimpath -tags="$$tags" -ldflags="$(GO_LDFLAGS)" -o "$$tmp/bot-hub-desktop" ./cmd/bot-hub-desktop; \
		else \
			go test -v ./cmd/bot-hub-desktop; \
			go build -trimpath -ldflags="$(GO_LDFLAGS)" -o "$$tmp/bot-hub-desktop" ./cmd/bot-hub-desktop; \
		fi; \
	fi

APP ?= bin/Pebble.app
MAC_MINI_SSH ?= mac-mini
MAC_MINI_APP ?= /Applications/Pebble.app
PREDATOR_SSH ?= predator
PREDATOR_BIN ?= /home/acer/srv/pebble/bin/pebble
PREDATOR_SERVICE ?= pebble.service
RES_BIN = $(APP)/Contents/Resources/bin
CODESIGN_IDENTITY ?=

app:
	@APP="$(APP)" APP_CONFIG="$(APP_CONFIG)" UNIVERSAL="$(UNIVERSAL)" DSYM="$(DSYM)" WHOLE_MODULE="$(WHOLE_MODULE)" \
		XCODE_CAS_PATH="$(XCODE_CAS_PATH)" REBUILD_SIDECAR="$(REBUILD_SIDECAR)" \
		CODESIGN_IDENTITY="$(CODESIGN_IDENTITY)" CODESIGN_RUNTIME="$(CODESIGN_RUNTIME)" \
		AGENT_DESKTOP_VERSION="$(AGENT_DESKTOP_VERSION)" AGENT_BROWSER_VERSION="$(AGENT_BROWSER_VERSION)" \
		VERIFY_HELPER_VERSIONS="$(VERIFY_HELPER_VERSIONS)" \
		GIT_COMMIT="$(GIT_COMMIT)" GO_TAGS="$(GO_TAGS)" GO_LDFLAGS="$(GO_LDFLAGS)" \
		FORCE_REBUILD="$(FORCE_REBUILD)" \
		./scripts/build-macos-app.sh full

app-fast:
	$(MAKE) app APP_CONFIG=Debug

app-ui:
	@APP="$(APP)" APP_CONFIG=Debug UNIVERSAL=0 DSYM=0 WHOLE_MODULE=0 \
		XCODE_CAS_PATH="$(XCODE_CAS_PATH)" REBUILD_SIDECAR="$(REBUILD_SIDECAR)" \
		CODESIGN_IDENTITY="$(CODESIGN_IDENTITY)" CODESIGN_RUNTIME="$(CODESIGN_RUNTIME)" \
		AGENT_DESKTOP_VERSION="$(AGENT_DESKTOP_VERSION)" AGENT_BROWSER_VERSION="$(AGENT_BROWSER_VERSION)" \
		VERIFY_HELPER_VERSIONS="$(VERIFY_HELPER_VERSIONS)" \
		GIT_COMMIT="$(GIT_COMMIT)" GO_TAGS="$(GO_TAGS)" GO_LDFLAGS="$(GO_LDFLAGS)" \
		FORCE_REBUILD="$(FORCE_REBUILD)" \
		./scripts/build-macos-app.sh ui

app-wails: desktop
	rm -rf "$(APP)" && mkdir -p "$(APP)/Contents/MacOS" "$(RES_BIN)"
	cp build/darwin/Info.plist "$(APP)/Contents/"
	cp build/darwin/AppIcon.icns "$(APP)/Contents/Resources/"
	cp -R build/darwin/*.lproj "$(APP)/Contents/Resources/"
	cp bin/bot-hub-desktop "$(APP)/Contents/MacOS/"
	ln -sf ../../MacOS/bot-hub-desktop "$(RES_BIN)/pebble"
	ln -sf pebble "$(RES_BIN)/bot-hub"
	@set -e; \
	for tool in agent-desktop agent-browser; do \
		src=$$(command -v "$$tool" 2>/dev/null || true); \
		if [ -z "$$src" ]; then \
			for cand in "/opt/homebrew/bin/$$tool" "/usr/local/bin/$$tool" "$$HOME/.nvm/versions/node"/*/bin/"$$tool"; do \
				if [ -x "$$cand" ]; then src="$$cand"; break; fi; \
			done; \
		fi; \
		if [ -z "$$src" ]; then \
			echo "ERROR: $$tool not found in PATH; install it before building $(APP)" >&2; \
			exit 1; \
		fi; \
		real=$$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$$src"); \
		cp "$$real" "$(RES_BIN)/$$tool"; \
		chmod +x "$(RES_BIN)/$$tool"; \
	done
	@arch=$$(uname -m); if [ "$$arch" = "x86_64" ]; then arch="x64"; fi; \
	bh=""; \
	for cand in "$$BOT_HOST_BIN" "$$(command -v bot-host 2>/dev/null || true)" \
		"$$HOME/.cache/opencode-bot/bin/bot-host-darwin-$$arch"; do \
		if [ -n "$$cand" ] && [ -f "$$cand" ]; then \
			bh=$$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$$cand"); \
			break; \
		fi; \
	done; \
	if [ -n "$$bh" ]; then \
		cp "$$bh" "$(RES_BIN)/bot-host" && chmod +x "$(RES_BIN)/bot-host"; \
	else \
		echo "note: bot-host not found; $(APP) will use OS fallback for remote desktop"; \
	fi
	@set -e; \
	IDENTITY="$(CODESIGN_IDENTITY)"; \
	if [ -z "$$IDENTITY" ]; then \
		IDENTITY=$$(security find-identity -v -p codesigning 2>/dev/null | awk '/Apple Development:/ {print $$2; exit}'); \
	fi; \
	if [ -z "$$IDENTITY" ]; then \
		IDENTITY=$$(security find-identity -v -p codesigning 2>/dev/null | awk '/Developer ID Application:/ {print $$2; exit}'); \
	fi; \
	if [ -z "$$IDENTITY" ]; then \
		IDENTITY=$$(security find-identity -v -p codesigning 2>/dev/null | awk '/Pebble Local Signing/ {print $$2; exit}'); \
	fi; \
	if [ -z "$$IDENTITY" ]; then \
		IDENTITY="-"; \
		echo "WARNING: No code signing identity found; falling back to ad-hoc signing (-). Every rebuild will reset macOS TCC permissions (Screen Recording / Documents / etc.). Install an Apple Development certificate or create a trusted 'Pebble Local Signing' certificate in Keychain." >&2; \
	fi; \
	echo "Signing $(APP) with identity: $$IDENTITY"; \
	for f in "$(RES_BIN)"/*; do \
		if [ -f "$$f" ] && [ ! -L "$$f" ]; then \
			codesign --force --sign "$$IDENTITY" "$$f"; \
		fi; \
	done; \
	codesign --force --sign "$$IDENTITY" "$(APP)"
	codesign --verify --deep --strict "$(APP)"

serve:
	go run ./cmd/pebble serve

chat:
	go run ./cmd/pebble chat $(or $(BOT),assistant)

status:
	go run ./cmd/pebble status

vet:
	@tags="$(GO_TAGS)"; \
	if [ "$$(uname -s)" = "Linux" ] && { ! command -v pkg-config >/dev/null 2>&1 || ! pkg-config --exists gtk4 webkitgtk-6.0 x11 2>/dev/null; }; then \
		tags="$${tags:+$${tags},}purego"; \
	fi; \
	go vet $${tags:+-tags="$$tags"} ./...

test:
	@tags="$(GO_TAGS)"; \
	if [ "$$(uname -s)" = "Linux" ] && { ! command -v pkg-config >/dev/null 2>&1 || ! pkg-config --exists gtk4 webkitgtk-6.0 x11 2>/dev/null; }; then \
		tags="$${tags:+$${tags},}purego"; \
	fi; \
	go test $${tags:+-tags="$$tags"} ./...

test-fast:
	go test $(GO_TAG_FLAGS) ./internal/... ./cmd/pebble ./cmd/libbothub

check-i18n:
	go test -v ./internal/i18ncheck

check-native:
	go test -v ./internal/nativecheck

check-web:
	go test -v ./internal/webcheck

check-ui: check-native check-web check-i18n

check-arch:
	go test -v ./internal/archcheck

test-web: ensure-web-deps
	cd web && npm test

e2e-remote:
	python3 scripts/e2e/remote_regression.py $(E2E_ARGS)

deploy-mac-mini:
	./scripts/deploy-mac-mini.sh "$(APP)" "$(MAC_MINI_SSH)" "$(MAC_MINI_APP)"

deploy-predator:
	./scripts/deploy-predator.sh "$(PREDATOR_SSH)" "$(PREDATOR_BIN)" "$(PREDATOR_SERVICE)"

ios-tunnel:
	./scripts/build-tunnel-ios.sh

ios-sim:
	@XCODE_CAS_PATH="$(XCODE_CAS_PATH)" GIT_COMMIT="$(GIT_COMMIT)" FORCE_REBUILD="$(FORCE_REBUILD)" \
		./scripts/build-ios-sim.sh

android-tunnel:
	ANDROID_ABIS="$(PEBBLE_ABIS)" ./scripts/build-tunnel-android.sh

android-native:
	@PEBBLE_ABIS="$(PEBBLE_ABIS)" FORCE_REBUILD="$(FORCE_REBUILD)" ./scripts/build-android-apk.sh release

android-native-debug:
	@PEBBLE_ABIS="$(PEBBLE_ABIS)" FORCE_REBUILD="$(FORCE_REBUILD)" ./scripts/build-android-apk.sh debug

android-fast:
	@PEBBLE_ABIS="$(FAST_ABIS)" FORCE_REBUILD="$(FORCE_REBUILD)" ./scripts/build-android-apk.sh fastRelease

regress-sandbox:
	./scripts/regression-sandbox.sh $(SANDBOX_ARGS)

regress-ui:
	./scripts/ui-regress.sh $(REGRESS_ARGS)

regress-collage:
	python3 scripts/regression_collage.py $(COLLAGE_ARGS)

regress-parallels:
	./scripts/parallels-regress.sh $(PARALLELS_ARGS)

provision-linux-vm:
	./scripts/parallels-provision-linux.sh $(LINUX_VM_ARGS)

version:
	python3 scripts/version.py show

version-check:
	python3 scripts/version.py check

version-sync:
	python3 scripts/version.py sync

version-plan:
	python3 scripts/version.py plan --auto-release-threshold "$(AUTO_RELEASE_THRESHOLD)"

bump:
	python3 scripts/version.py bump "$(or $(BUMP),patch)" $(BUMP_ARGS)

release-prepare:
	@if [ -z "$(BUMP)" ]; then \
		echo "Usage: make release-prepare BUMP=<patch|minor|major|alpha|beta|rc|build|X.Y.Z[-pre]>" >&2; \
		exit 1; \
	fi
	./scripts/release/prepare.sh "$(BUMP)" $(RELEASE_ARGS)

release-cli:
	./scripts/release/build-cli.sh

release-macos:
	./scripts/release/package-macos.sh

release-android:
	./scripts/release/package-android.sh

release-ios:
	./scripts/release/archive-ios.sh

release-checksums:
	./scripts/release/checksums.sh
