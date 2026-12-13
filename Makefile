.PHONY: worktree-bootstrap ensure-web-deps web build desktop verify-wails app app-fast app-ui app-wails deploy-mac-mini deploy-predator serve chat status vet test test-fast check-i18n check-native check-web check-ui check-arch test-web e2e-remote ios-tunnel ios-sim android-tunnel android-native android-native-debug android-fast regress-sandbox regress-ui regress-parallels provision-linux-vm version version-check version-sync version-plan bump release-prepare release-cli release-macos release-android release-ios release-checksums

VERSION ?= $(shell python3 scripts/version.py show --field version)
GIT_COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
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

worktree-bootstrap:
	./scripts/worktree-bootstrap.sh $(BOOTSTRAP_ARGS)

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

web: ensure-web-deps
	cd web && npm run build

BIN ?= bin/pebble

build:
	mkdir -p "$(dir $(BIN))"
	go build -trimpath $(GO_TAG_FLAGS) -ldflags="$(GO_LDFLAGS)" -o "$(BIN)" ./cmd/pebble
	@if [ "$(BIN)" = "bin/pebble" ]; then ln -sf pebble bin/bot-hub; fi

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
	@set -e; \
	if [ "$(UNIVERSAL)" = "1" ]; then \
		echo "ERROR: UNIVERSAL=1 is unsupported because the Go sidecar and bundled helpers are single-arch; build per-architecture packages instead" >&2; \
		exit 1; \
	fi; \
	arch=$$(uname -m); \
	dest_args="-destination platform=macOS,arch=$$arch"; arch_args="ONLY_ACTIVE_ARCH=YES"; dsym_args=""; swift_args=""; cas_path="$(XCODE_CAS_PATH)"; \
	if [ "$(DSYM)" != "1" ]; then \
		dsym_args="DEBUG_INFORMATION_FORMAT=dwarf"; \
	fi; \
	if [ "$(APP_CONFIG)" = "Release" ] && [ "$(WHOLE_MODULE)" != "1" ]; then \
		swift_args="SWIFT_COMPILATION_MODE=incremental SWIFT_OPTIMIZATION_LEVEL=-O"; \
	fi; \
	if [ -z "$$cas_path" ]; then \
		dd=$$(defaults read com.apple.dt.Xcode IDECustomDerivedDataLocation 2>/dev/null || true); \
		case "$$dd" in \
			/*) cas_path="$$dd/CompilationCache.noindex" ;; \
			*) cas_path="$$HOME/Library/Caches/Pebble/CompilationCache.noindex" ;; \
		esac; \
	fi; \
	sidecar_out="bin/pebble"; \
	if [ "$(APP)" != "bin/Pebble.app" ]; then \
		sidecar_out="build/apple-mac/pebble"; \
		mkdir -p build/apple-mac; \
	else \
		mkdir -p bin; \
	fi; \
	go_pid=""; xcode_pid=""; \
	cleanup() { \
		if [ -n "$$go_pid" ]; then kill "$$go_pid" 2>/dev/null || true; fi; \
		if [ -n "$$xcode_pid" ]; then kill "$$xcode_pid" 2>/dev/null || true; fi; \
	}; \
	trap cleanup EXIT INT TERM; \
	(go build -trimpath $(GO_TAG_FLAGS) -ldflags="$(GO_LDFLAGS)" -o "$$sidecar_out" ./cmd/pebble && if [ "$$sidecar_out" = "bin/pebble" ]; then ln -sf pebble bin/bot-hub; fi) & \
	go_pid=$$!; \
	xcodebuild -project apps/apple/Pebble.xcodeproj -scheme PebbleMac -configuration "$(APP_CONFIG)" -derivedDataPath build/apple-mac \
		$$dest_args $$arch_args $$dsym_args $$swift_args \
		PEBBLE_GIT_COMMIT="$(GIT_COMMIT)" \
		ENABLE_PREVIEWS=NO \
		COMPILATION_CACHE_ENABLE_CACHING=YES \
		COMPILATION_CACHE_CAS_PATH="$$cas_path" \
		CODE_SIGN_IDENTITY=- CODE_SIGNING_REQUIRED=NO CODE_SIGNING_ALLOWED=NO build & \
	xcode_pid=$$!; \
	wait "$$go_pid"; go_pid=""; \
	wait "$$xcode_pid"; xcode_pid=""; \
	trap - EXIT INT TERM
	rm -rf "$(APP)" && mkdir -p "$(dir $(APP))"
	cp -R "build/apple-mac/Build/Products/$(APP_CONFIG)/Pebble.app" "$(APP)"
	mkdir -p "$(RES_BIN)"
	@if [ ! -f "$(APP)/Contents/Resources/AppIcon.icns" ] && [ -f build/darwin/AppIcon.icns ]; then \
		cp build/darwin/AppIcon.icns "$(APP)/Contents/Resources/AppIcon.icns"; \
	fi
	@if [ "$(APP)" != "bin/Pebble.app" ]; then \
		cp build/apple-mac/pebble "$(RES_BIN)/pebble"; \
	else \
		cp bin/pebble "$(RES_BIN)/pebble"; \
	fi
	chmod +x "$(RES_BIN)/pebble"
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
		if [ "$(VERIFY_HELPER_VERSIONS)" = "1" ]; then \
			want_ver=""; \
			if [ "$$tool" = "agent-desktop" ]; then want_ver="$(AGENT_DESKTOP_VERSION)"; fi; \
			if [ "$$tool" = "agent-browser" ]; then want_ver="$(AGENT_BROWSER_VERSION)"; fi; \
			got_ver=$$("$$real" --version 2>&1 || true); \
			case "$$got_ver" in \
				*"$$want_ver"*) ;; \
				*) echo "ERROR: $$tool version mismatch: got '$$got_ver', expected '$$want_ver'" >&2; exit 1 ;; \
			esac; \
		fi; \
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
	RUNTIME_FLAGS=""; \
	if [ "$$IDENTITY" != "-" ] && { [ "$(CODESIGN_RUNTIME)" = "1" ] || printf '%s' "$$IDENTITY" | grep -q "^Developer ID Application:" || \
		security find-identity -v -p codesigning 2>/dev/null | grep -F -- "$$IDENTITY" | grep -q "Developer ID Application:"; }; then \
		RUNTIME_FLAGS="--options runtime --timestamp"; \
	fi; \
	for f in "$(RES_BIN)"/*; do \
		if [ -f "$$f" ] && [ ! -L "$$f" ]; then \
			codesign --force $$RUNTIME_FLAGS --sign "$$IDENTITY" "$$f"; \
		fi; \
	done; \
	codesign --force $$RUNTIME_FLAGS --sign "$$IDENTITY" --entitlements apps/apple/Pebble/PebbleMac.entitlements "$(APP)"
	codesign --verify --deep --strict "$(APP)"

app-fast:
	$(MAKE) app APP_CONFIG=Debug

app-ui:
	@set -e; \
	arch=$$(uname -m); \
	cas_path="$(XCODE_CAS_PATH)"; \
	if [ -z "$$cas_path" ]; then \
		dd=$$(defaults read com.apple.dt.Xcode IDECustomDerivedDataLocation 2>/dev/null || true); \
		case "$$dd" in \
			/*) cas_path="$$dd/CompilationCache.noindex" ;; \
			*) cas_path="$$HOME/Library/Caches/Pebble/CompilationCache.noindex" ;; \
		esac; \
	fi; \
	sidecar_out="bin/pebble"; \
	if [ "$(APP)" != "bin/Pebble.app" ]; then \
		sidecar_out="build/apple-mac/pebble"; \
		mkdir -p build/apple-mac; \
	else \
		mkdir -p bin; \
	fi; \
	need_sidecar=0; \
	go_pid=""; xcode_pid=""; \
	cleanup() { \
		if [ -n "$$go_pid" ]; then kill "$$go_pid" 2>/dev/null || true; fi; \
		if [ -n "$$xcode_pid" ]; then kill "$$xcode_pid" 2>/dev/null || true; fi; \
	}; \
	trap cleanup EXIT INT TERM; \
	if [ "$(REBUILD_SIDECAR)" = "1" ] || [ ! -x "$(RES_BIN)/pebble" ]; then \
		need_sidecar=1; \
		(go build -trimpath $(GO_TAG_FLAGS) -ldflags="$(GO_LDFLAGS)" -o "$$sidecar_out" ./cmd/pebble && if [ "$$sidecar_out" = "bin/pebble" ]; then ln -sf pebble bin/bot-hub; fi) & \
		go_pid=$$!; \
	fi; \
	xcodebuild -project apps/apple/Pebble.xcodeproj -scheme PebbleMac -configuration Debug -derivedDataPath build/apple-mac \
		-destination "platform=macOS,arch=$$arch" ONLY_ACTIVE_ARCH=YES \
		DEBUG_INFORMATION_FORMAT=dwarf \
		PEBBLE_GIT_COMMIT="$(GIT_COMMIT)" \
		ENABLE_PREVIEWS=NO \
		COMPILATION_CACHE_ENABLE_CACHING=YES \
		COMPILATION_CACHE_CAS_PATH="$$cas_path" \
		CODE_SIGN_IDENTITY=- CODE_SIGNING_REQUIRED=NO CODE_SIGNING_ALLOWED=NO build & \
	xcode_pid=$$!; \
	if [ "$$need_sidecar" = "1" ]; then wait "$$go_pid"; go_pid=""; fi; \
	wait "$$xcode_pid"; xcode_pid=""; \
	trap - EXIT INT TERM; \
	mkdir -p "$(APP)" "$(RES_BIN)"; \
	rsync -a --delete --exclude '/Contents/Resources/bin' --exclude '/Contents/_CodeSignature' \
		"build/apple-mac/Build/Products/Debug/Pebble.app/" "$(APP)/"; \
	if [ ! -f "$(APP)/Contents/Resources/AppIcon.icns" ] && [ -f build/darwin/AppIcon.icns ]; then \
		cp build/darwin/AppIcon.icns "$(APP)/Contents/Resources/AppIcon.icns"; \
	fi; \
	resign_names=""; \
	if [ "$$need_sidecar" = "1" ]; then \
		cp -f "$$sidecar_out" "$(RES_BIN)/pebble"; \
		chmod +x "$(RES_BIN)/pebble"; \
		ln -sf pebble "$(RES_BIN)/bot-hub"; \
		resign_names="$$resign_names pebble"; \
	elif [ ! -L "$(RES_BIN)/bot-hub" ]; then \
		ln -sf pebble "$(RES_BIN)/bot-hub"; \
	fi; \
	for tool in agent-desktop agent-browser; do \
		src=$$(command -v "$$tool" 2>/dev/null || true); \
		if [ -z "$$src" ]; then \
			for cand in "/opt/homebrew/bin/$$tool" "/usr/local/bin/$$tool" "$$HOME/.nvm/versions/node"/*/bin/"$$tool"; do \
				if [ -x "$$cand" ]; then src="$$cand"; break; fi; \
			done; \
		fi; \
		if [ -z "$$src" ]; then \
			if [ -x "$(RES_BIN)/$$tool" ]; then continue; fi; \
			echo "ERROR: $$tool not found in PATH; install it before building $(APP)" >&2; \
			exit 1; \
		fi; \
		real=$$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$$src"); \
		if [ ! -x "$(RES_BIN)/$$tool" ] || [ "$$real" -nt "$(RES_BIN)/$$tool" ]; then \
			cp -f "$$real" "$(RES_BIN)/$$tool"; \
			chmod +x "$(RES_BIN)/$$tool"; \
			resign_names="$$resign_names $$tool"; \
		fi; \
	done; \
	bh_arch=$$(uname -m); if [ "$$bh_arch" = "x86_64" ]; then bh_arch="x64"; fi; \
	bh=""; \
	for cand in "$$BOT_HOST_BIN" "$$(command -v bot-host 2>/dev/null || true)" \
		"$$HOME/.cache/opencode-bot/bin/bot-host-darwin-$$bh_arch"; do \
		if [ -n "$$cand" ] && [ -f "$$cand" ]; then \
			bh=$$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$$cand"); \
			break; \
		fi; \
	done; \
	if [ -n "$$bh" ]; then \
		if [ ! -x "$(RES_BIN)/bot-host" ] || [ "$$bh" -nt "$(RES_BIN)/bot-host" ]; then \
			cp -f "$$bh" "$(RES_BIN)/bot-host" && chmod +x "$(RES_BIN)/bot-host"; \
			resign_names="$$resign_names bot-host"; \
		fi; \
	elif [ ! -x "$(RES_BIN)/bot-host" ]; then \
		echo "note: bot-host not found; $(APP) will use OS fallback for remote desktop"; \
	fi; \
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
	echo "Signing $(APP) (incremental) with identity: $$IDENTITY"; \
	RUNTIME_FLAGS=""; \
	if [ "$$IDENTITY" != "-" ] && { [ "$(CODESIGN_RUNTIME)" = "1" ] || printf '%s' "$$IDENTITY" | grep -q "^Developer ID Application:" || \
		security find-identity -v -p codesigning 2>/dev/null | grep -F -- "$$IDENTITY" | grep -q "Developer ID Application:"; }; then \
		RUNTIME_FLAGS="--options runtime --timestamp"; \
	fi; \
	for name in $$resign_names; do \
		codesign --force $$RUNTIME_FLAGS --sign "$$IDENTITY" "$(RES_BIN)/$$name"; \
	done; \
	codesign --force $$RUNTIME_FLAGS --sign "$$IDENTITY" --entitlements apps/apple/Pebble/PebbleMac.entitlements "$(APP)"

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
	go vet $(GO_TAG_FLAGS) ./...

test:
	go test $(GO_TAG_FLAGS) ./...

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
	$(MAKE) ios-tunnel
	@set -e; \
	arch=$$(uname -m); \
	cas_path="$(XCODE_CAS_PATH)"; \
	if [ -z "$$cas_path" ]; then \
		dd=$$(defaults read com.apple.dt.Xcode IDECustomDerivedDataLocation 2>/dev/null || true); \
		case "$$dd" in \
			/*) cas_path="$$dd/CompilationCache.noindex" ;; \
			*) cas_path="$$HOME/Library/Caches/Pebble/CompilationCache.noindex" ;; \
		esac; \
	fi; \
	xcodebuild -project apps/apple/Pebble.xcodeproj -scheme Pebble -configuration Debug -derivedDataPath build/apple-ios-sim \
		-destination "generic/platform=iOS Simulator" \
		ARCHS="$$arch" \
		ONLY_ACTIVE_ARCH=YES \
		PEBBLE_GIT_COMMIT="$(GIT_COMMIT)" \
		ENABLE_PREVIEWS=NO \
		DEBUG_INFORMATION_FORMAT=dwarf \
		COMPILATION_CACHE_ENABLE_CACHING=YES \
		COMPILATION_CACHE_CAS_PATH="$$cas_path" \
		CODE_SIGN_IDENTITY=- CODE_SIGNING_REQUIRED=NO CODE_SIGNING_ALLOWED=NO build

android-tunnel:
	ANDROID_ABIS="$(PEBBLE_ABIS)" ./scripts/build-tunnel-android.sh

android-native: android-tunnel
	cd apps/android && ./gradlew :app:assembleRelease $(if $(strip $(PEBBLE_ABIS)),-Ppebble.abis=$(PEBBLE_ABIS))

android-native-debug: android-tunnel
	cd apps/android && ./gradlew :app:assembleDebug $(if $(strip $(PEBBLE_ABIS)),-Ppebble.abis=$(PEBBLE_ABIS))

android-fast:
	ANDROID_ABIS="$(FAST_ABIS)" ./scripts/build-tunnel-android.sh
	cd apps/android && ./gradlew :app:assembleFastRelease -Ppebble.abis="$(FAST_ABIS)"

regress-sandbox:
	./scripts/regression-sandbox.sh $(SANDBOX_ARGS)

regress-ui:
	./scripts/ui-regress.sh $(REGRESS_ARGS)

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
	python3 scripts/version.py plan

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
