.PHONY: worktree-bootstrap ensure-web-deps clean-caches install-gc-agent web _web-slow build build-fast _build-slow desktop _desktop-slow verify-wails app app-fast app-ui app-wails deploy-mac-mini deploy-predator serve chat status vet test test-fast sync-icons check-icons check-web-layout check-i18n check-native check-web check-ui check-arch check test-web test-ios-ui test-ios-perf test-chat-roundtrip test-chat-apple-e2e test-chat-cross-device e2e-remote ios-tunnel ios-sim android-tunnel android-native android-native-debug android-fast android-test regress-sandbox regress-ui regress-collage regress-parallels provision-linux-vm version version-check version-sync version-plan bump release-prepare release-cli release-macos release-windows release-android release-ios release-ios-ipa release-checksums

_USER_VERSION_OVR := $(if $(filter undefined,$(origin VERSION)),,v=$(VERSION))
_USER_COMMIT_OVR := $(if $(filter undefined,$(origin GIT_COMMIT)),,c=$(GIT_COMMIT))
_USER_DATE_OVR := $(if $(filter undefined,$(origin BUILD_DATE)),,d=$(BUILD_DATE))
_USER_TAGS_OVR := $(if $(filter undefined,$(origin GO_TAGS)),,t=$(GO_TAGS))
_USER_LDFLAGS_OVR := $(if $(filter undefined,$(origin GO_LDFLAGS)),,l=$(GO_LDFLAGS))
_PEBBLE_GO_OVR_SIG := $(_USER_VERSION_OVR)|$(_USER_COMMIT_OVR)|$(_USER_DATE_OVR)|$(_USER_TAGS_OVR)|$(_USER_LDFLAGS_OVR)

ifeq ($(origin VERSION), undefined)
VERSION = $(eval VERSION := $(shell sed -n 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' version.json 2>/dev/null | head -n 1))$(VERSION)
endif
ifeq ($(origin GIT_COMMIT), undefined)
GIT_COMMIT = $(eval GIT_COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown))$(GIT_COMMIT)
endif
ifeq ($(origin BUILD_DATE), undefined)
BUILD_DATE = $(eval BUILD_DATE := $(shell TZ=UTC0 git show -s --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ HEAD 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ))$(BUILD_DATE)
endif
VERSION_LDFLAGS = -X bot-hub/internal/protocol.AppVersion=$(VERSION) -X bot-hub/internal/protocol.BuildCommit=$(GIT_COMMIT) -X bot-hub/internal/protocol.BuildDate=$(BUILD_DATE) -X bot-hub/internal/protocol.EmbeddedVersionStamp=PEBBLE_META_V1:$(VERSION):$(GIT_COMMIT):END
GO_LDFLAGS ?= -s -w $(VERSION_LDFLAGS)
ifeq ($(origin GO_TAGS), undefined)
GO_TAGS = $(eval GO_TAGS := $(shell grep -v '^\#' scripts/go-build-tags.txt | grep -v '^$$' | paste -sd, -))$(GO_TAGS)
endif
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
PEBBLE_GO_JOBS ?=
GO_JOBS_FLAG = $(if $(strip $(PEBBLE_GO_JOBS)),-p "$(PEBBLE_GO_JOBS)")
PEBBLE_GO_NICE ?=
HEAVY_SLOT ?= ./scripts/heavy-slot.sh
AUTO_RELEASE_THRESHOLD ?= 30

define _PEBBLE_L1_HELPERS
_l1_stat3() { stat -c '%s:%Y:%i' "$$1" "$$2" "$$3" 2>/dev/null || stat -f '%z:%m:%i' "$$1" "$$2" "$$3" 2>/dev/null || true; }; \
_l1_git_head() { \
	gd=".git"; \
	if [ -f .git ]; then \
		read -r _p gd < .git || return 1; \
		[ "$$_p" = "gitdir:" ] || return 1; \
	fi; \
	[ -f "$$gd/HEAD" ] && [ -f "$$gd/index" ] || return 1; \
	read -r _h1 _h2 < "$$gd/HEAD" || return 1; \
	if [ "$$_h1" = "ref:" ]; then \
		cgd="$$gd"; \
		if [ -f "$$gd/commondir" ]; then \
			read -r _cd < "$$gd/commondir" || return 1; \
			case "$$_cd" in /*) cgd="$$_cd" ;; *) cgd="$$gd/$$_cd" ;; esac; \
		fi; \
		if [ -f "$$gd/$$_h2" ]; then read -r _GIT_HEAD < "$$gd/$$_h2" || return 1; \
		elif [ -f "$$cgd/$$_h2" ]; then read -r _GIT_HEAD < "$$cgd/$$_h2" || return 1; \
		else return 1; fi; \
	else _GIT_HEAD="$$_h1"; fi; \
	_GIT_IDX_PATH="$$gd/index"; \
	[ -n "$$_GIT_HEAD" ]; \
}
endef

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
			$(HEAVY_SLOT) --label web-npm-ci -- sh -c 'cd web && npm ci'; \
		fi; \
	fi; \
	if [ -n "$$lock_hash" ] && [ -d web/node_modules ] && [ "$$(cat "$$stamp" 2>/dev/null)" != "$$lock_hash" ]; then \
		printf '%s\n' "$$lock_hash" > "$$stamp"; \
	fi

web:
	@set -e; \
	$(_PEBBLE_L1_HELPERS); \
	l1_file="build/.stamps/web-dist.stamp.l1"; \
	node_bin="$$(command -v node 2>/dev/null || true)"; \
	if [ "$(FORCE_REBUILD)" != "1" ] && [ "$${PEBBLE_NO_BUILD_CACHE:-0}" != "1" ] && [ "$${PEBBLE_DISABLE_L1_FASTPATH:-0}" != "1" ] && [ -f "$$l1_file" ] && [ -f internal/web/dist/index.html ] && _l1_git_head; then \
		. "$$l1_file"; \
		_s="$$(_l1_stat3 "$$node_bin" internal/web/dist/index.html "$$_GIT_IDX_PATH")"; \
		set -- $$_s; \
		if [ "$$2" = "$$L1_OUT_STAT" ] && [ "$$node_bin:$$1" = "$$L1_ENV_SIG" ] && [ "$$_GIT_HEAD" = "$$L1_GIT_HEAD" ] && [ "$$3" = "$$L1_GIT_INDEX_STAT" ]; then \
			if [ -z "$$(find web \( -name node_modules -o -name dist -o -name .vite \) -prune -o -newer "$$l1_file" -print -quit 2>/dev/null)" ]; then \
				echo "web-dist: up-to-date (l1:$$L1_KEY_SHORT)"; \
				exit 0; \
			fi; \
		fi; \
	fi; \
	_ns="$$(stat -c '%s:%Y:%i' "$$node_bin" 2>/dev/null || stat -f '%z:%m:%i' "$$node_bin" 2>/dev/null || true)"; \
	$(MAKE) --no-print-directory _web-slow _WEB_L1_ENV_SIG="$$node_bin:$$_ns"

_web-slow:
	@set -e; \
	node_ver=$$(node -v 2>/dev/null || true); \
	key_file="build/.stamps/web-dist.key"; \
	if FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py fetch --namespace web-dist --git-path web --salt "node=$$node_ver" --output internal/web/dist --stamp build/.stamps/web-dist.stamp --sentinel index.html --key-out "$$key_file" --l1-env-sig "$(_WEB_L1_ENV_SIG)"; then \
		exit 0; \
	fi; \
	$(MAKE) ensure-web-deps; \
	$(HEAVY_SLOT) --label web-build -- sh -c 'cd web && npm run build'; \
	key=$$(cat "$$key_file" 2>/dev/null || true); \
	FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py store --namespace web-dist $${key:+--key "$$key"} --git-path web --salt "node=$$node_ver" --output internal/web/dist --stamp build/.stamps/web-dist.stamp --sentinel index.html --max-entries 3 --l1-env-sig "$(_WEB_L1_ENV_SIG)"

BIN ?= bin/pebble
_BIN_SLUG = $(subst /,_,$(BIN))

build:
	@set -e; \
	$(_PEBBLE_L1_HELPERS); \
	l1_file="build/.stamps/go-pebble-$(_BIN_SLUG).stamp.l1"; \
	go_bin="$$(command -v go 2>/dev/null || true)"; \
	if [ "$(FORCE_REBUILD)" != "1" ] && [ "$${PEBBLE_NO_BUILD_CACHE:-0}" != "1" ] && [ "$${PEBBLE_DISABLE_L1_FASTPATH:-0}" != "1" ] && [ -f "$$l1_file" ] && [ -f "$(BIN)" ] && _l1_git_head; then \
		. "$$l1_file"; \
		_s="$$(_l1_stat3 "$$go_bin" "$(BIN)" "$$_GIT_IDX_PATH")"; \
		set -- $$_s; \
		env_sig="$$go_bin:$$1:$${GOOS:-}|$${GOARCH:-}|$${CGO_ENABLED:-}|$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}|$(_PEBBLE_GO_OVR_SIG)"; \
		if [ "$$2" = "$$L1_OUT_STAT" ] && [ "$$env_sig" = "$$L1_ENV_SIG" ] && [ "$$_GIT_HEAD" = "$$L1_GIT_HEAD" ] && [ "$$3" = "$$L1_GIT_INDEX_STAT" ]; then \
			if [ -z "$$(find cmd/pebble internal go.mod go.sum scripts/go-build-tags.txt version.json internal/web/dist -newer "$$l1_file" -print -quit 2>/dev/null)" ]; then \
				if [ "$(BIN)" = "bin/pebble" ] && [ ! -L bin/bot-hub ]; then ln -sf pebble bin/bot-hub; fi; \
				echo "go-pebble: up-to-date (l1:$$L1_KEY_SHORT)"; \
				exit 0; \
			fi; \
		fi; \
	fi; \
	_gs="$$(stat -c '%s:%Y:%i' "$$go_bin" 2>/dev/null || stat -f '%z:%m:%i' "$$go_bin" 2>/dev/null || true)"; \
	$(MAKE) --no-print-directory _build-slow BIN="$(BIN)" _BUILD_L1_ENV_SIG="$$go_bin:$$_gs:$${GOOS:-}|$${GOARCH:-}|$${CGO_ENABLED:-}|$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}|$(_PEBBLE_GO_OVR_SIG)"

_build-slow:
	@set -e; \
	mkdir -p "$(dir $(BIN))"; \
	go_meta=$$(go env GOVERSION GOOS GOARCH CGO_ENABLED | tr '\n' '|'); \
	stamp="build/.stamps/go-pebble-$(_BIN_SLUG).stamp"; \
	key_file="build/.stamps/go-pebble-$(_BIN_SLUG).key"; \
	if ! FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py fetch --namespace go-pebble \
		--git-path cmd/pebble --git-path internal --git-path go.mod --git-path go.sum --git-path scripts/go-build-tags.txt \
		--extra-path internal/web/dist \
		--salt "go=$$go_meta" --salt "cgo_flags=$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}" --salt "tags=$(GO_TAGS)" --salt "ldflags=$(GO_LDFLAGS)" \
		--output "$(BIN)" --stamp "$$stamp" --executable --key-out "$$key_file" --l1-env-sig "$(_BUILD_L1_ENV_SIG)"; then \
		$(HEAVY_SLOT) --label go-build -- $(PEBBLE_GO_NICE) go build $(GO_JOBS_FLAG) -trimpath $(GO_TAG_FLAGS) -ldflags="$(GO_LDFLAGS)" -o "$(BIN)" ./cmd/pebble; \
		key=$$(cat "$$key_file" 2>/dev/null || true); \
		FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py store --namespace go-pebble \
			$${key:+--key "$$key"} \
			--git-path cmd/pebble --git-path internal --git-path go.mod --git-path go.sum --git-path scripts/go-build-tags.txt \
			--extra-path internal/web/dist \
			--salt "go=$$go_meta" --salt "cgo_flags=$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}" --salt "tags=$(GO_TAGS)" --salt "ldflags=$(GO_LDFLAGS)" \
			--output "$(BIN)" --stamp "$$stamp" --max-entries 3 --l1-env-sig "$(_BUILD_L1_ENV_SIG)"; \
	fi; \
	if [ "$(BIN)" = "bin/pebble" ]; then ln -sf pebble bin/bot-hub; fi

DESKTOP_BIN ?= bin/bot-hub-desktop
_DESKTOP_BIN_SLUG = $(subst /,_,$(DESKTOP_BIN))

desktop:
	@set -e; \
	$(_PEBBLE_L1_HELPERS); \
	l1_file="build/.stamps/go-desktop-$(_DESKTOP_BIN_SLUG).stamp.l1"; \
	go_bin="$$(command -v go 2>/dev/null || true)"; \
	if [ "$(FORCE_REBUILD)" != "1" ] && [ "$${PEBBLE_NO_BUILD_CACHE:-0}" != "1" ] && [ "$${PEBBLE_DISABLE_L1_FASTPATH:-0}" != "1" ] && [ -f "$$l1_file" ] && [ -f "$(DESKTOP_BIN)" ] && [ -f internal/web/dist/index.html ] && _l1_git_head; then \
		. "$$l1_file"; \
		_s="$$(_l1_stat3 "$$go_bin" "$(DESKTOP_BIN)" "$$_GIT_IDX_PATH")"; \
		set -- $$_s; \
		env_sig="$$go_bin:$$1:$${GOOS:-}|$${GOARCH:-}|$${CGO_ENABLED:-}|$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}|$(_PEBBLE_GO_OVR_SIG)"; \
		if [ "$$2" = "$$L1_OUT_STAT" ] && [ "$$env_sig" = "$$L1_ENV_SIG" ] && [ "$$_GIT_HEAD" = "$$L1_GIT_HEAD" ] && [ "$$3" = "$$L1_GIT_INDEX_STAT" ]; then \
			if [ -z "$$(find cmd/bot-hub-desktop internal go.mod go.sum scripts/go-build-tags.txt version.json internal/web/dist -newer "$$l1_file" -print -quit 2>/dev/null)" ]; then \
				echo "go-desktop: up-to-date (l1:$$L1_KEY_SHORT)"; \
				exit 0; \
			fi; \
		fi; \
	fi; \
	_gs="$$(stat -c '%s:%Y:%i' "$$go_bin" 2>/dev/null || stat -f '%z:%m:%i' "$$go_bin" 2>/dev/null || true)"; \
	$(MAKE) --no-print-directory _desktop-slow DESKTOP_BIN="$(DESKTOP_BIN)" _DESKTOP_L1_ENV_SIG="$$go_bin:$$_gs:$${GOOS:-}|$${GOARCH:-}|$${CGO_ENABLED:-}|$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}|$(_PEBBLE_GO_OVR_SIG)"

_desktop-slow:
	@set -e; \
	if [ ! -f internal/web/dist/index.html ]; then \
		echo "ERROR: internal/web/dist/index.html is missing; run 'make web' before 'make desktop'." >&2; \
		exit 1; \
	fi; \
	tags="$(GO_TAGS)"; \
	if [ "$$(uname -s)" = "Linux" ] && [ "$$(go env GOOS)" = "linux" ] && { ! command -v pkg-config >/dev/null 2>&1 || ! pkg-config --exists gtk4 webkitgtk-6.0 x11 2>/dev/null; }; then \
		case ",$$tags," in \
			*,purego,*) ;; \
			*) tags="$${tags:+$${tags},}purego" ;; \
		esac; \
	fi; \
	mkdir -p "$(dir $(DESKTOP_BIN))"; \
	go_meta=$$(go env GOVERSION GOOS GOARCH CGO_ENABLED | tr '\n' '|'); \
	stamp="build/.stamps/go-desktop-$(_DESKTOP_BIN_SLUG).stamp"; \
	key_file="build/.stamps/go-desktop-$(_DESKTOP_BIN_SLUG).key"; \
	if ! FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py fetch --namespace go-desktop \
		--git-path cmd/bot-hub-desktop --git-path internal --git-path go.mod --git-path go.sum --git-path scripts/go-build-tags.txt \
		--extra-path internal/web/dist \
		--salt "go=$$go_meta" --salt "cgo_flags=$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}" --salt "tags=$$tags" --salt "ldflags=$(GO_LDFLAGS)" \
		--output "$(DESKTOP_BIN)" --stamp "$$stamp" --executable --key-out "$$key_file" --l1-env-sig "$(_DESKTOP_L1_ENV_SIG)"; then \
		$(HEAVY_SLOT) --label go-desktop -- $(PEBBLE_GO_NICE) go build $(GO_JOBS_FLAG) -trimpath $${tags:+-tags="$$tags"} -ldflags="$(GO_LDFLAGS)" -o "$(DESKTOP_BIN)" ./cmd/bot-hub-desktop; \
		key=$$(cat "$$key_file" 2>/dev/null || true); \
		FORCE_REBUILD="$(FORCE_REBUILD)" python3 scripts/build-cache.py store --namespace go-desktop \
			$${key:+--key "$$key"} \
			--git-path cmd/bot-hub-desktop --git-path internal --git-path go.mod --git-path go.sum --git-path scripts/go-build-tags.txt \
			--extra-path internal/web/dist \
			--salt "go=$$go_meta" --salt "cgo_flags=$${CGO_CFLAGS:-}|$${CGO_LDFLAGS:-}" --salt "tags=$$tags" --salt "ldflags=$(GO_LDFLAGS)" \
			--output "$(DESKTOP_BIN)" --stamp "$$stamp" --max-entries 3 --l1-env-sig "$(_DESKTOP_L1_ENV_SIG)"; \
	fi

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

.PHONY: check-origin-sync
check-origin-sync:
	@if [ "$${ALLOW_STALE_DEPLOY:-0}" != "1" ] && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then \
		git fetch origin main --quiet 2>/dev/null || true; \
		behind="$$(git rev-list --count HEAD..origin/main 2>/dev/null || echo 0)"; \
		ahead="$$(git rev-list --count origin/main..HEAD 2>/dev/null || echo 0)"; \
		if [ "$$behind" -gt 0 ]; then \
			echo "[sync-guard] WARNING: local HEAD is $$behind commit(s) behind origin/main. Run 'git pull --rebase origin main' first so builds do not miss remote changes (set ALLOW_STALE_DEPLOY=1 to silence)." >&2; \
			if [ "$${STRICT_ORIGIN_SYNC:-0}" = "1" ]; then exit 1; fi; \
		fi; \
		if [ "$$ahead" -gt 0 ]; then \
			echo "[sync-guard] NOTE: local HEAD is $$ahead commit(s) ahead of origin/main. Push to origin/main so other machines stay in sync." >&2; \
		fi; \
	fi

app: check-origin-sync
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
	@bh=""; \
	if [ -n "$$BOT_HOST_BIN" ] && [ -f "$$BOT_HOST_BIN" ]; then \
		bh=$$(python3 -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$$BOT_HOST_BIN"); \
	fi; \
	if [ -n "$$bh" ]; then \
		cp "$$bh" "$(RES_BIN)/bot-host" && chmod +x "$(RES_BIN)/bot-host"; \
	else \
		rm -f "$(RES_BIN)/bot-host"; \
	fi
	rm -f "$(RES_BIN)/agent-desktop" "$(RES_BIN)/agent-browser"
	@set -e; \
	IDENTITY="$(CODESIGN_IDENTITY)"; \
	if [ -z "$$IDENTITY" ]; then \
		IDENTITY=$$(security find-identity -v -p codesigning 2>/dev/null | awk '/Developer ID Application:/ {print $$2; exit}'); \
	fi; \
	if [ -z "$$IDENTITY" ]; then \
		IDENTITY=$$(security find-identity -v -p codesigning 2>/dev/null | awk '/Apple Development:/ {print $$2; exit}'); \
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
	$(HEAVY_SLOT) --label go-vet -- go vet $${tags:+-tags="$$tags"} ./...

test:
	@tags="$(GO_TAGS)"; \
	if [ "$$(uname -s)" = "Linux" ] && { ! command -v pkg-config >/dev/null 2>&1 || ! pkg-config --exists gtk4 webkitgtk-6.0 x11 2>/dev/null; }; then \
		tags="$${tags:+$${tags},}purego"; \
	fi; \
	$(HEAVY_SLOT) --label go-test -- go test $(GO_JOBS_FLAG) $${tags:+-tags="$$tags"} ./...

build-fast:
	@$(MAKE) --no-print-directory build BIN="$(BIN)" PEBBLE_GO_JOBS="$(PEBBLE_GO_JOBS)"

test-fast:
	@pkgs="$(GO_TEST_PKGS)"; \
	if [ -z "$$pkgs" ]; then \
		pkgs="./internal/... ./cmd/pebble ./cmd/libbothub"; \
	fi; \
	$(HEAVY_SLOT) --label go-test-fast -- go test $(GO_JOBS_FLAG) -short $(GO_TAG_FLAGS) $$pkgs

sync-icons:
	python3 scripts/sync_icons.py

check-icons:
	python3 scripts/sync_icons.py --check

check-web-layout:
	node scripts/web-layout-audit.mjs

check-i18n:
	go test -v ./internal/i18ncheck

check-native:
	go test -v ./internal/nativecheck

check-web:
	go test -v ./internal/webcheck

check-ui:
	@set -e; \
	log_dir="$$(mktemp -d)"; \
	trap 'rm -rf "$$log_dir"' EXIT; \
	python3 scripts/sync_icons.py --check >"$$log_dir/icons.log" 2>&1 & pid_icons=$$!; \
	go test $(GO_JOBS_FLAG) -v ./internal/nativecheck ./internal/webcheck ./internal/i18ncheck >"$$log_dir/go.log" 2>&1 & pid_go=$$!; \
	rc=0; \
	wait "$$pid_icons" || rc=1; \
	wait "$$pid_go" || rc=1; \
	cat "$$log_dir/icons.log"; \
	cat "$$log_dir/go.log"; \
	exit "$$rc"

check-arch:
	go test -v ./internal/archcheck

check:
	@set -e; \
	log_dir="$$(mktemp -d)"; \
	trap 'rm -rf "$$log_dir"' EXIT; \
	python3 scripts/sync_icons.py --check >"$$log_dir/icons.log" 2>&1 & pid_icons=$$!; \
	go test $(GO_JOBS_FLAG) -v ./internal/archcheck ./internal/nativecheck ./internal/webcheck ./internal/i18ncheck >"$$log_dir/go.log" 2>&1 & pid_go=$$!; \
	rc=0; \
	wait "$$pid_icons" || rc=1; \
	wait "$$pid_go" || rc=1; \
	cat "$$log_dir/icons.log"; \
	cat "$$log_dir/go.log"; \
	exit "$$rc"

test-web: ensure-web-deps
	$(HEAVY_SLOT) --label web-test -- sh -c 'cd web && npm test'

test-ios-ui:
	./scripts/run-ios-ui-tests.sh $(IOS_UI_TEST_ARGS)

test-ios-perf:
	./scripts/run-ios-perf-tests.sh $(IOS_PERF_TEST_ARGS)

test-chat-roundtrip: web build
	node scripts/chat-roundtrip-e2e.mjs $(ROUNDTRIP_ARGS)

test-chat-apple-e2e:
	python3 scripts/apple-chat-roundtrip-e2e.py --self-test
	@if [ "$${APPLE_LIVE:-0}" = "1" ]; then \
		python3 scripts/apple-chat-roundtrip-e2e.py --app "$(APP)" --bin "$(BIN)" $(APPLE_ROUNDTRIP_ARGS); \
	fi

test-chat-cross-device:
	python3 -m unittest scripts/e2e/test_chat_cross_device_lifecycle.py
	python3 scripts/e2e/chat_cross_device_lifecycle_e2e.py $(CROSS_E2E_ARGS)

e2e-remote:
	python3 scripts/e2e/remote_regression.py $(E2E_ARGS)

deploy-mac-mini: check-origin-sync
	./scripts/deploy-mac-mini.sh "$(APP)" "$(MAC_MINI_SSH)" "$(MAC_MINI_APP)"

deploy-predator: check-origin-sync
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

android-test:
	./scripts/android-gradle.sh :app:testDebugUnitTest $(ANDROID_GRADLE_ARGS)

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
	python3 scripts/sync_icons.py --refresh-syso

version-plan:
	python3 scripts/version.py plan --auto-release-threshold "$(AUTO_RELEASE_THRESHOLD)"

bump:
	python3 scripts/version.py bump "$(or $(BUMP),patch)" $(BUMP_ARGS)
	python3 scripts/sync_icons.py --refresh-syso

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

release-windows:
	./scripts/release/package-windows.sh

release-android:
	./scripts/release/package-android.sh

release-ios:
	./scripts/release/archive-ios.sh

release-ios-ipa:
	./scripts/release/package-ios.sh

release-checksums:
	./scripts/release/checksums.sh

.PHONY: test-stream-lab test-stream-lab-fast test-voice-contracts test-voice-fast test-voice-e2e test-voice-ui-apple test-voice-ui-android
test-stream-lab:
	python3 scripts/streamlab/run.py $(STREAMLAB_ARGS)

test-stream-lab-fast:
	python3 scripts/streamlab/run.py --self-test
	python3 scripts/streamlab/run.py --targets web,macos --mode dual --dry-run $(STREAMLAB_FAST_ARGS)

test-voice-contracts:
	$(HEAVY_SLOT) --label go-test-voice -- go test $(GO_JOBS_FLAG) -race -count=1 ./internal/nativecheck ./internal/hub -run 'TestVoicePermissions|TestVoicePolishGoldenContract'

test-voice-fast:
	@set -e; \
	log_dir="$$(mktemp -d)"; \
	trap 'rm -rf "$$log_dir"' EXIT; \
	t_all=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
	(t0=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
	 rc_go=0; \
	 go test $(GO_JOBS_FLAG) -race -count=1 ./internal/nativecheck ./internal/config ./internal/hub ./internal/channel -run 'TestVoicePermissions|VoicePolish|TestBackgroundModel|TestSanitizeVoicePolish|TestTrimVoicePolish|TestValidateVoicePolish|TestHTTPVoicePolish|TestHTTPBackgroundModel' || rc_go=$$?; \
	 t1=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
	 awk -v s="$$t0" -v e="$$t1" 'BEGIN{printf "[go-voice] %.2fs\n", e-s}'; \
	 exit "$$rc_go") >"$$log_dir/go.log" 2>&1 & pid_go=$$!; \
	pid_apple=""; \
	if [ -x ./scripts/run-apple-tests.sh ] && command -v swiftc >/dev/null 2>&1; then \
		(t0=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
		 rc_ap=0; \
		 ./scripts/run-apple-tests.sh voice || rc_ap=$$?; \
		 t1=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
		 awk -v s="$$t0" -v e="$$t1" 'BEGIN{printf "[apple-voice] %.2fs\n", e-s}'; \
		 exit "$$rc_ap") >"$$log_dir/apple.log" 2>&1 & pid_apple=$$!; \
	else \
		echo "[apple-voice] skipped (scripts/run-apple-tests.sh or swiftc unavailable)" >"$$log_dir/apple.log"; \
	fi; \
	pid_android=""; \
	if [ -x ./scripts/android-gradle.sh ] && [ -x ./apps/android/gradlew ]; then \
		(t0=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
		 rc_an=0; \
		 ./scripts/android-gradle.sh :app:testDebugUnitTest --tests 'ai.pebble.android.voice.*' --parallel --build-cache --configuration-cache --console=plain || rc_an=$$?; \
		 t1=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
		 awk -v s="$$t0" -v e="$$t1" 'BEGIN{printf "[android-voice] %.2fs\n", e-s}'; \
		 exit "$$rc_an") >"$$log_dir/android.log" 2>&1 & pid_android=$$!; \
	else \
		echo "[android-voice] skipped (apps/android/gradlew unavailable)" >"$$log_dir/android.log"; \
	fi; \
	rc=0; \
	wait "$$pid_go" || rc=1; \
	if [ -n "$$pid_apple" ]; then wait "$$pid_apple" || rc=1; fi; \
	if [ -n "$$pid_android" ]; then wait "$$pid_android" || rc=1; fi; \
	t_end=$$(python3 -c 'import time; print(f"{time.monotonic():.3f}")'); \
	echo "=== Go Voice Tests ==="; cat "$$log_dir/go.log"; \
	echo "=== Apple Voice Tests ==="; cat "$$log_dir/apple.log"; \
	echo "=== Android Voice Tests ==="; cat "$$log_dir/android.log"; \
	awk -v s="$$t_all" -v e="$$t_end" 'BEGIN{printf "=== Total: %.2fs ===\n", e-s}'; \
	exit "$$rc"

test-voice-e2e:
	./scripts/test-voice-e2e.sh

test-voice-ui-apple:
	./scripts/run-ios-ui-tests.sh --only-testing PebbleUITests/VoiceInputUITests

test-voice-ui-android:
	./scripts/android-gradle.sh :app:testDebugUnitTest --tests "ai.pebble.android.voice.*" :app:compileDebugAndroidTestKotlin

.PHONY: stress-sync stress-sync-fast
SYNC_STRESS_REPORT_DIR ?= build/sync-stress-report
SYNC_STRESS_PROFILE ?= standard

stress-sync-fast:
	SYNC_STRESS_REPORT_DIR="$(SYNC_STRESS_REPORT_DIR)" go test $(GO_JOBS_FLAG) -short -race -count=1 -v $(GO_TAG_FLAGS) ./internal/stress/syncstress/...

stress-sync:
	SYNC_STRESS_PROFILE="$(SYNC_STRESS_PROFILE)" SYNC_STRESS_REPORT_DIR="$(SYNC_STRESS_REPORT_DIR)" go test $(GO_JOBS_FLAG) -race -count=1 -timeout=10m -v $(GO_TAG_FLAGS) ./internal/stress/syncstress/...
