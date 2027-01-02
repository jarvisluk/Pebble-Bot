# Changelog

All notable changes to Pebble will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [v0.3.279] - 2027-01-02

### Features
- **update**: enable idle auto-apply by default across backend and clients (`612ea05ab`)
- **alerts**: unify 6 system alerts across desktop/mobile and surface push errors (`a059159eb`)

### Bug Fixes
- **project**: avoid stale worktree WIP snapshots racing concurrent commits (`235aa2978`)
- **channel**: preserve UTF-8 boundaries in channel and mcp truncation (`90d6a1a04`)
- **scheduler**: use rune-boundary UTF-8 truncation and add vault unit tests (`b20af4dbd`)
- **hub**: guard main-bot failure wakeup turns in fenced-orphan tests (`340e8f559`)
- **test**: assert rune count for truncated MCP errorBrief (`a5e8aa209`)
- **web**: extract dependency-free sharedSecondTickCore for standalone node test (`405e5c3b2`)
- **channel**: zero popped v1 frame slot, deflake v2 test, reuse sync VC, validate mcp telemetry (`80bf9aa4a`)
- **hub**: harden MCP tool telemetry and embed mirror trackers on Hub (`6ef6e6477`)
- **hub**: ignore main-bot failure wakeup turn in TestTaskFailurePreservesLastProgressAndAction (`bff740dcd`)
- **alerts**: suppress spurious initial empty system_alerts SSE and align cross-slice tests (`7b639f35b`)
- **composer**: restore visible vertical scrollbar, viewport height cap, and caret scroll-to-bottom on long input across Web and Apple (`5e4925b39`)
- **windows**: replace HiDPI-shrunk WebView2 non-client drag with full-width titlebar drag, 8-way resize, and sysmenu bridge (`5ff8d1870`)
- **hub**: harden background tasks, cards, ripples, wakeups, and push reliability (`7298c61d2`)
- **scheduler**: unify tiered failure governance for routines, dream, webhooks, and election vetoes (`e0f67d877`)
- **resilience**: eliminate silent background failures, false-online states, and thin-node takeover gaps (`0163a5318`)
- **mesh**: forward harness-backed composer predictions and background model tasks to capable peers (`1a0597ffa`)
- **quota**: extract agy/claude/codex account identities and align cross-client dedup (`42f8594d2`)

### Performance
- **state**: add partial indexes for non-empty messages.media_json lookups (`a49e359b1`)
- **native**: reuse regex/JSON codecs and stop expired countdown loops (`3e2c40686`)
- **web**: stop expired join approval countdown, gate hidden maintenance polling, add lifecycle and alert tests (`3556ac73b`)
- **native**: reuse Apple formatters and stop expired Android timers (`c384ee18c`)
- **web**: discover web/tests in test runner and optimize ApprovalCard expiry timer (`8380ad665`)
- **syncer**: rune-safe MCP error brief truncation and bounded lazy local read (`a07b70d48`)
- **durable**: split dbMu/cacheMu, use O(1) LRU, reuse tx helper, track busy retries (`3e2f54242`)
- **state**: add cross-bot partial index for pending cards (`06c63200b`)
- **android**: reuse HubJson in ComposerAttachmentActions (`b95199145`)
- **web**: share 1s tick across live turn and queue timers and dedupe resync_required loads (`9ffe85397`)
- **memlog**: skip unchanged reindex reads and batch !idxReady dedup (`ba1eac97a`)
- **state**: index media fallback lookups and bound daily run query by date window (`d2a81db74`)

### Maintenance
- fix wall-clock and escalation-window assumptions in quota and dream governance tests (`6c069076b`)
- **deps**: sync pebble-kit to 1f9dedf (`fd478f025`)
- **durable**: annotate intentional SQLITE_BUSY contention sleep for archcheck (`b3a3446f3`)
- **deps**: sync pebble-kit to ed3c45c (`71a54cd8c`)
- **deps**: sync pebble-kit to bac49d1 (`181cb8489`)
- bump version to 0.3.279 (build 672) (`4b4772eb5`)
- bump version to 0.3.278 (build 671) (`54637cc47`)

## [v0.3.277] - 2027-01-01

### Features
- **desktop**: sync pebble-kit trackpad scroll fidelity and add remote Space/Mission Control controls (`8fda0bea3`)
- **windows**: add dedicated 32px desktop titlebar and remove topbar right-avoidance (`beaf6e563`)
- **update**: redesign approval cards and runtime upgrade flow (1A+2A+3A) (`970bf4b4a`)
- **update**: async persistent update-apply approvals with direct callback swap (`20a6e0bc6`)
- **settings**: unify 4-layer host-local settings ownership and cross-host confirmation cards (`4c107a992`)
- **cluster**: expose per-node hardware specs and live task counts to bots (`62fce1f07`)
- **telemetry**: implement P0+P1+P2 kernel, memory, storage, stream, sync, hub & mobile telemetry (`3f2841ef3`)

### Bug Fixes
- **sync**: fix mirror staging ref leak, stale ref storm, remote settings 403, and idle runnerd drift (`61889b092`)
- **hub**: harden cross-host workdir routing and call_tool telemetry (`4d2c33695`)
- **intranet**: strict HTTP web probing, PID dedup, Windows process names, and StageNewTab scroll (`3508abca3`)
- **desktop**: sync Windows WebView2 parent position and defer focus to keep CJK IME attached (`7afe5efd0`)
- **channel**: guard HTTPServer.updater read in bootstrap against concurrent init (`34faa95bd`)
- **hub**: retire leaked mesh QUIC conns, warm up goroutine baseline, and skip refs/upstream/HEAD symref (`04bb1be62`)
- **hub**: eliminate lane deadlock/reset race and add lock-free telemetry (`1724c861b`)
- **eventlog**: wait briefly for inbound sync slot release to avoid back-to-back EOF race (`4722d30b1`)
- **auth**: prevent local desktop auth deadlock and add auto-refresh loop across Windows, Web, and macOS (`bfb4411ea`)
- **live-turn**: isolate streaming turn buffers across turns, handoff, steer, and remote sync (`19f069011`)
- **mesh**: read early-reject RPC responses even when server closes stream during write (`37a6b02a7`)
- **mobile**: replace remaining jsonDecoder refs and add missing Compose imports (`958c07036`)
- **memory**: detach search cache singleflight rebuild and preserve project scope on dream supersede (`ea80591ac`)
- **hub**: guard lane bot race, align cliff model, and gate computer_use split instructions (`7d692336d`)
- **hub**: preserve dream lesson incremental cursor and batch task error notes (`f88edc85d`)
- **project**: harden peer mirror fetch teardown, essential-ref fallback, and local git proxy reuse (`b642b9acf`)
- **cluster**: gate cluster prompt to multi-node, serialize compute probe, and harden race stress tests (`b1208ae61`)

### Performance
- **web**: single-pass ChatMessageList scans, DesktopStage polling guards, and BotInfoView memoization (PB2-D) (`9bdcda237`)
- **channel**: optimize mesh stream queue, framing/JSON pools, sync delta decode & add telemetry (`a64498b31`)
- **storage**: optimize message JSON encoding, compaction scans, and eventlog projection (`b2d26f2a0`)
- **memory**: add singleflight cache rebuilds, preserve text caches on embed sync, and pool search scratch (`cea3a1830`)
- **core**: add cluster observability and reduce hot-path allocations (`37d97916c`)
- **mobile**: reuse Apple formatters/codecs and trim Android Compose churn (`4bd8e19e5`)
- **web**: split chat-view chunk and isolate streaming turn hot path (`b08837967`)
- **state**: push down GetContextStats aggregation and reduce scan allocs (`7047db8d3`)
- **memory**: singleflight searchCache rebuild and keep text cache on embedding sync (`02fbcc101`)
- **kernel**: add Linux inotify memory watch, cache capability probes, pool search scratch, and batch access writes (`5f0824f88`)

### Documentation
- **prompt**: sync list_devices hardware/load specs, task_spawn requires/scatter placement, and async update approval cards (`3244602a9`)

### Maintenance
- bump version to 0.3.277 (build 670) (`1b30b796d`)
- bump version to 0.3.276 (build 669) (`5d0b7a852`)
- bump version to 0.3.275 (build 668) (`dc3f17cf7`)
- **deps**: sync pebble-kit Apple generated helpers (db8c0fa) (`1f26ad819`)
- bump version to 0.3.274 (build 667) (`db8d5d50a`)
- bump version to 0.3.273 (build 666) (`69d4fb53c`)
- **deps**: sync pebble-kit 0.14.8 (0abe541) (`cc9aca58b`)
- bump version to 0.3.272 (build 665) (`8364a983b`)
- bump version to 0.3.271 (build 664) (`3ec3d43c3`)
- bump version to 0.3.270 (build 663) (`4b8a4631f`)
- bump version to 0.3.269 (build 662) (`478dffb22`)
- bump version to 0.3.268 (build 661) (`9cfd649d6`)
- bump version to 0.3.267 (build 660) (`1a5313c24`)
- bump version to v0.3.266 (build 659) (`9547dd126`)
- **memory**: replace time.Sleep with channel sync in search cache day8 tests (`0ddb5a8c3`)
- **sync**: revert direct edits to pebble-kit generated Swift files (`98169bb49`)
- bump version to 0.3.265 (build 658) (`ededef92d`)
- bump version to 0.3.264 (build 657) (`68126d7ff`)

## [v0.3.263] - 2027-01-01

### Features
- **hub**: wire scatter placement, slotCap/load1m/os/arch, and requires tags (`1b926168e`)
- **ui**: surface compact host badges on sub-tasks across Web and Apple (`66faa8377`)
- **execplane**: implement scatter placement and thread-safe peer reservations (`711afd762`)
- **agy**: surface live retry state across Hub, Web, Apple, and Android (`bfd61b35a`)
- **release**: converge Windows to unified Pebble.exe and fix download card layout (`e81516297`)
- **health**: add tmp_pack/runner-version health checks and exclude build artifacts from checkpoints (`f314215e3`)
- **deploy**: add pre-deploy health gates and post-deploy verification with rollback (`3278476be`)
- **desktop**: show physical machines at top level and unify in-window display switcher (`927ce1f09`)
- **web**: align narrow-viewport composer attachment menu with Plan 1 bottom sheet (`c4a68ecd6`)

### Bug Fixes
- **ci**: trigger auto-release after CI completes and defer when pending (`0ce4ab497`)
- **ci**: synchronize ripple stall watchdog test wakes (`ebfbdc5fc`)
- **project**: fast-reject repeat 413 receive-pack and decouple standby mirror fetch (`0e900893f`)
- **project**: clean git mirror tmp_objdir/tmp_pack leaks and harden HTTP 413 sync backoff (`711e846b8`)
- **web**: replace hardcoded 10px font-size in host-badge with var(--fs-xs) (`3e33a763e`)
- **ci**: eliminate sleep in agy retry test and sync pebble-kit go.mod pin (`98a7ade1b`)
- **git**: harden checkpoint excludes, 413 backoff persistence, and tmp_pack cleanup (`a88563e4b`)
- **ci**: eliminate test sleep in eventlog and allow headless local host in desktop targets test (`c37d929d7`)
- **hub**: unify internal wakeup source checks to stop no_response leaks (`5487ee159`)
- **ios**: restore native sheet corner radius and Liquid Glass material on attachment sheet (`0211d0db9`)
- **composer**: preserve IME composition on first Pinyin keystroke across Apple, Web, and Android (`f644136cf`)
- **quota**: prevent idle sliding reset false alerts and enforce dailyCap dispatch counts (`c95823bf7`)
- **desktop**: validate virtual slot names before read-only pool peek (`d0dbd87c8`)
- **deploy**: pass captured health baseline to post-deploy even with --force (`60cef77ad`)
- **durable**: bound step caches, prune stale tables, and remove silent :memory: fallback (`152d8d58b`)
- **mesh**: prevent eventlog sync storm, enforce leader caps TTL, and return runnerd drain errors (`f7cb29587`)
- **ci**: pin pebble-kit checkout to go.mod SHA and harden release gates (`2887e1de4`)
- **hub**: reap stale runner_detached inflight runs and release lane on reattach failure (`5a2f96f9f`)
- **project**: backoff on HTTP 413 git push, serialize node fetches, and clean stale tmp_pack/locks (`87ba64f04`)
- **build**: cap Mac Mini heavy-slot to 1 and bound default xcodebuild jobs (`dfdba44af`)
- **hub**: guard task wake recovery against in-flight flushes (`d7d781e42`)
- **sync**: prevent stale portable meta reconcile from rolling back newer bot field timestamps (`745262223`)
- **watchdog**: unify 15m stall checks, silent allow, escalating pressure, and cross-host grace (`56fb00b87`)
- **desktop**: preserve normalized remote HID coords and bump pebble-kit for virtual display bounds (`aeea81351`)
- warm-route internal wakeups and fix cross_host_superseded divider (`db06c515a`)

### Performance
- **build**: auto-budget GOMAXPROCS and GOFLAGS -p per heavy slot (`0bfec9cb2`)
- **ios**: avoid vertical ScrollView tap delay on compact attachment sheet (`e30745891`)
- **ios**: eliminate main-thread stalls and tighten detent sizing on attachment sheet (`6c60ae74f`)
- **apple**: cache regexGroups, reuse locale JSONDecoder, and bound secondary bot hydration (`073cae7e3`)
- **android**: remember LiveTurnCard labels and drop real waits in cache/voice tests (`3f1a5764b`)
- **web**: two-pointer seq merge in liveTurn and decouple LiveTurnCard static timeline (`2916d237b`)
- **channel**: cache live sync status flags, stoppable warm-route backoff timers, and partial portable marshal cache (`654fa5151`)
- **storage**: align durable SQLite PRAGMAs, prepare ListTaskIDs, bump state cache_size (`4b563348d`)
- **hub**: fix task wake coalescing race, remove global coalescer lock, optimize queue push/pop (`d10efd0fa`)

### Maintenance
- bump version to 0.3.263 (build 656) (`f6de07a72`)
- **execplane**: add shared scatter placement and peer slot/load contract fields (`dd78a1b6d`)
- bump version to 0.3.262 (build 655) (`c4668ddd6`)
- add P0-P2 first-principles guards, golden traces, and testing rules (`ccc3bb24c`)
- bump version to 0.3.261 (build 654) (`36f38f209`)
- bump version to 0.3.260 (build 653) (`16491dcde`)
- bump version to 0.3.259 (build 652) (`f1480f5fa`)
- **chaos**: add fast lifecycle and fault-injection regression tests (`5917273a8`)
- **sync**: sync PebbleDiagnosticsLogger.swift from pebble-kit (`eb8055bd7`)
- **deps**: bump pebble-kit to e8f5706c74d9 (0.14.5) (`ef06aebc3`)
- **hub**: shorten sub-second pausable timeout waits in takeover_async_test (`a025b2690`)
- bump version to 0.3.258 (build 651) (`f734bc422`)
- bump version to 0.3.257 (build 650) (`055c21977`)
- bump version to 0.3.256 (build 649) (`198d24d74`)
- bump version to 0.3.255 (build 648) (`f6f6f7ea9`)
- bump version to 0.3.254 (build 647) (`4d3d3550c`)

## [v0.3.253] - 2027-01-01

### Features
- **desktop**: integrate discrete line scroll and trackpad phase mapping across Go, Web, Apple, and Android (`72d34252e`)
- **live-activity**: unify bots and takeover into single Live Activity card and fix cancel cleanup (`aedf5e845`)
- **android**: support composer image copy/cut and drag-and-drop (`a12913586`)
- **android**: fold contiguous background activity into single-line summary bar (`7110dcaa5`)
- **apple**: support composer image copy/cut and desktop drag-and-drop (`15ad7a48b`)
- **web**: support composer image copy/cut and desktop drag-and-drop (`fac7cf1d7`)
- **apple**: bundle contiguous background activity between prose bubbles into single-line summary bar (`d7744502a`)
- **web**: fold consecutive background activity items into single-line summary bar (`adfdf9e97`)

### Bug Fixes
- **watchdog**: guard remote-origin tasks and sync keep-waiting state across nodes (`44b8f1060`)
- **apple**: clamp composer ghost prediction height without greedy safeAreaInset expansion (`426fb3d3c`)
- **config**: preserve remote settings field timestamps on initial apply and portable export (`946feac33`)
- **syncer**: prevent racy-second hash cache poisoning across sync_files and fileHashCache (`c7ed17ae8`)
- **hub**: record SessionContext field LWW timestamps only for changed fields (`da63096e5`)
- **ci**: eliminate settings field LWW race and Robolectric FileProvider cache pollution (`53aff519e`)
- **ui**: align Workspace Panel leading/trailing baselines across Web, Apple, and Android (`e564e28eb`)
- **hub**: prevent duplicate remote wakeup recovery race and fix ChatMessageList prop (`9fa400472`)
- **apple**: slice detectPastedTextFormat lines on UTF-8 bytes to preserve CRLF (20270101c) (`b236d45ee`)
- **web**: restore taskLocalizedNotice import in StageTaskPane after merge (`89330ff3f`)

### Performance
- **apple**: optimize streaming markdown cache, prose fold memo, and live turn keys (`aabe6709f`)
- **android**: key markdown details/list blocks, coalesce settings refresh, and switch fast-path tests to runTest (`5e82c4db8`)
- **web**: split entry chunks, ref-drive PebbleAvatarSvg, memoize MessageRow fence scan (`ab33e1480`)
- **syncer**: eliminate reflection fallback in VectorClock.appendJSON (`15cc808e4`)
- **eventlog**: batch idIndex lookup in group commit and optimize idIndex.addBatch (`8c0b609c7`)
- **hub**: use RLock for approval/question/allowlist read paths and avoid repeated timestamp parsing (`1b00ab015`)
- **web**: isolate task streaming state into taskStreamStore (20270101c) (`cb422364a`)
- **apple**: precompute TableBlockView metadata and add UTF-8 fast-path line slicing to PastedTextAttachment (20270101c) (`513a3586e`)
- **android**: add O(1) prefix dispatch for LocalizedNotice and fast char scanners for PastedTextAttachment (20270101c) (`ec372ffb4`)
- **network**: fix fleet wake drop race and batch manifest ETag hashing (`613ea06f6`)
- **storage**: avoid redundant stepsCache copies and pool embedding buffers (`1d818d14a`)
- **hub**: optimize liveText snapshot updates, event payload allocs, and SSE frame locking (`dcc540192`)

### Documentation
- **appstore**: align App Store metadata and site positioning to AI Agent Orchestrator (`c5c90af2f`)

### Maintenance
- bump version to 0.3.253 (build 646) (`f91a2c8a7`)
- bump version to 0.3.252 (build 645) (`bb59c964f`)
- **web**: drop DesktopHealthDock generated mirror assertion from webPerf20270101d (`c2ee76aa5`)
- **deps**: bump pebble-kit to d3897c26234f (`e8962a85f`)
- **web**: sync DesktopHealthDock.tsx mirror from pebble-kit cd2f36d33f3c (`6c7ceaff5`)
- **hub**: replace time.Sleep with runtime.Gosched in perf 20270101d polling (`26bdd33f8`)
- **deps**: bump pebble-kit to cd2f36d33f3c (`d5564b75c`)
- **perf**: eliminate serial wait in slow API and cross-bot pause tests (`33d38696d`)
- **apple**: harden macOS synthetic clicks and gesture teardown in BubbleFoldLayoutXCTests (`ff4e02755`)
- bump version to 0.3.250 (build 643) (`3d7d94caa`)
- bump version to 0.3.249 (build 642) (`702b3cb5a`)
- **deps**: upgrade pebble-kit to 59493f6b485e (`5a2ff6d46`)
- **perf**: eliminate 8s sync waits in scheduler failover tests and real CLI probe in quota alert test (`4d6576c10`)

## [v0.3.248] - 2026-12-31

### Features
- **android**: surface pinned artifacts in bot info when non-empty (`ca77cc423`)
- **android**: unify contextCache single gate, wire thinking flag, and align footer typography (`7eee6c001`)
- **apple**: unify contextCache single gate and wire thinking chat flag (`cf83f1b17`)
- **web**: unify contextCache gating and wire thinking detail flag (`e48486b85`)
- **web**: surface pinned artifacts in bot info overview when non-empty (`a74ea6628`)
- **apple**: anchor iOS chat header title leading and expose pinned artifacts in BotInfo (`4ff5e302d`)
- **p1**: ghost card & desktop lock cleanup, Stage terminal/preview truth state, quota/MCP offline grading, mobile fast failover & desktop auto-reconnect (`e4419ab9d`)
- primary host offline alert, APNs Vault HA, Vault conflict UI, and curtain crash recovery (`f03e6719f`)
- **voice**: ASR offline failover, preserved-audio retry & engine switch across all clients (`0de1a6d8b`)
- **vault**: upgrade import with Apple zero-CSV CXP, Chrome/Edge local read, and Scheme 1 dialog (`ed90b1387`)
- **settings**: reorganize settings IA & Developer & Diagnostics zone (Plan A) (`f14adfaa6`)
- **i18n**: add structured localization for errors, task statuses, and reset notices (`9708d59b8`)
- **safety**: startup sync gate, 4-step failover, streaming freeze, stale >24h confirm, routine/watch convergence, anti-backfill, worktree GC & git crash lock guard (`084f1b154`)
- **sync**: cross-host compaction replay, live search reindex, artifact/dedup 404 safety, and offline concurrent merge (`7cf03be1e`)
- **chat**: slim collapsed takeover banner and deduplicate bottom dock across Web, Android, and Apple (`bc7ec46ef`)

### Bug Fixes
- **hub**: register coalesced task wake batch before SQLite persist to prevent startup recovery double-delivery (`67859cb67`)
- **ci**: fix primary_host_monitor lanesMu data race and vector cache backfill test race (`d51b1b2fc`)
- **scripts**: avoid macOS NoDisplaySleepAssertion in headless web audits (`d36249778`)
- **live**: prevent stale remote bot_status/deltas from resurrecting settled remoteLiveBots (`762aae9bf`)
- **channel**: restore /api/vault/import/browsers routes dropped during prior merge (`15c96441d`)
- **channel**: restore vault browser import routes dropped in merge (`b7a639f61`)
- **merge**: restore vault browser import routes in internal/channel/http.go (`31a7105eb`)
- **android**: strip collab images before links for exact regex parity (`c3cc95164`)
- **sync**: serialize portable meta cache updates and avoid stale async SQLite overwrite (`2e7c8ad42`)
- **chat**: fix user message multi-select and unify selection UI/hit area across Web, Apple, and Android (`3085d8142`)
- **android**: advance SSE cursor on resume/resync, prevent liveTurn resurrection, and merge chunks by UTF-16 offset (`ba0e70eea`)
- **live**: add UTF-16 chunk offsets, align bootstrap cursor, clear synced remoteLiveBots (`c29ca5bd3`)
- **web**: harden reconnect cursor floor, durable liveTurn reconciliation, anti-resurrection gates, and UTF-16 offset chunk merging (`820130b29`)
- **apple**: harden reconnect cursor, durable reply reconciliation, anti-revive gate, and UTF-16 offset chunk merge (`4e66e69f8`)

### Performance
- **android**: replace collab summary regex chain with single-pass scanner (`fe17b9928`)
- **apple**: byte-level streaming split scan, outbox fallback fast-exit, and cache hydration preallocation (pb-apple-01a) (`73c1cf40b`)
- **web**: skip single-line span balancing and escapeHtml for safe syntax tokens (20270101a) (`751ab09b0`)
- **network**: pool peer proxy & syncer JSON buffers and coalesce live-sync backoff locks (20270101a) (`8ee9763b5`)
- **storage**: lazy-prepare hot state queries, reuse tx stmts in read-state import, and avoid Event double-copy in GetEventsBatch (`a1b674baf`)
- **core**: reduce Scheduler.Sync allocs/lock contention and skip early-exit seed estimation (20270101a) (`086642878`)

### Maintenance
- bump version to 0.3.248 (build 641) (`06b8bcc8a`)
- bump version to 0.3.247 (build 640) (`c53100166`)
- bump version to 0.3.246 (build 639) (`65835e4be`)
- bump version to 0.3.245 (build 638) (`3844d846d`)
- **scheduler**: avoid local-timezone timer race in Dream scheduler tests (`6539774a0`)
- bump version to 0.3.244 (build 637) (`4a88d4958`)
- bump version to 0.3.243 (build 636) (`4045a6bcc`)
- **go**: fix startup wakeup/worktree-gc data races in hub and scheduler tests (`0b69adf09`)
- bump version to 0.3.242 (build 635) (`e7445cc8b`)
- bump version to 0.3.242 (build 635) (`554fa9c6f`)
- **deps**: bump pebble-kit to b108bc442feb (0.14.1) (`1b8b1ff54`)
- **mcp**: eliminate 1.5s dead-port retry waits in discover_tools tests (`a3e3cb8dd`)
- bump version to 0.3.241 (build 634) (`470be66ba`)

## [v0.3.240] - 2026-12-31

### Features
- **hub**: add cumulative failure/wait context and escalation across ripple, routine, model, and cross-bot flows (`e57583702`)
- **watchdog**: expose full stall decision context and require verification evidence (`dbc40ea4e`)
- **prediction**: switch draft prediction to silence-first two-gate policy (`b4a2d8d37`)
- **ha**: cross-node ledger sync, fast offline failover, Live Activity cleanup, and alert folding (`2236680ed`)
- **sync**: auto-sync isolated worktrees across hosts with offline failover (`4c7534056`)
- **routines**: sync executable scripts, guard portability, and gracefully skip offline pinned hosts (`0d084b4d3`)
- **prompts**: enforce minimum task granularity and >=3 Ripple consolidation (`42826421d`)
- **harness**: add Kimi K3.1 Pro Highspeed pricing and Kimi K3 5m/1h cache write rate (`9a55ecbf2`)
- **android**: deduplicate quota page into pure account view (`be8b5d70c`)
- **quota**: unify cross-host account dedup, history merge, and accountAliases response (`8589d3a35`)
- **web**: switch Quota page to account-centric cross-host dedup view (`7b465845a`)
- **apple**: deduplicate quota page by account across hosts (`8c42271ff`)

### Bug Fixes
- **tasks**: align stage launcher, ripple cards, and standalone lists with queued exclusion (`92d3b5f2a`)
- **composer**: align draft prediction typography and expand up to 4 lines across platforms (`f7385fc96`)
- **tasks**: exclude queued waiting_deps tasks from running counts across all platforms (`a690cc382`)
- **ha**: close #100/#101 offline failover, cluster reconcile, paused_offline workflows, and real syncstress handler (`1e85cda81`)
- **hub**: enforce single consumption for async cross-bot dispatches (`7e4c58649`)
- **worktree**: canonicalize remote workdir matching and make EnsureTargetWorktree idempotent (`54e03d1fd`)
- **mobile**: use SFSafariViewController for iOS Tailscale login and real device hostnames (`e3e16a9e3`)
- **vault**: prevent same-domain multi-account overwrites on secret save and proposals (`e0aac5c28`)
- **mesh**: upgrade pebble-kit for Linux IPv6 Tailscale table 52 diagnostic fix (`a2b2a0e74`)
- **desktop**: prevent WAN StillJPEG watchdog loop, fix JPEG codec diagnostics, and preserve cross-host virtual takeover targets (`df866bcb3`)
- **apple**: use native segmented picker across settings sub-tabs and form switchers (`bb94f563e`)
- **apple**: open macOS remote desktop in dedicated window and isolate window-fit (`f6f3ab28f`)
- **mesh**: classify Tailcat underlay via pebble-kit inspector and harden same-LAN desktop routing (`4b52301a9`)
- **quota**: reconcile shared i18n scope and align cross-client history/secret guards (`f116c4787`)
- **auth**: allow bot-scoped tokens to manage own pinned artifacts (`aef3a6c3e`)
- **memory**: enforce dismissal on Dream UPDATE, isolate ScopeProject dedup/hygiene, and guard Global Dream project ACL (`3e80aefdd`)
- **hub**: apply cliff cap to resume safety and align resolved-model window fallbacks (`17e091c9a`)
- **harness**: cap native auto-compact threshold below model long-context pricing cliffs (`59b917fef`)

### Refactoring
- **android**: redesign mobile attachment sheet with Plan 1 layout (`6494a61b2`)
- **apple**: redesign mobile attachment sheet with Plan 1 layout (`ba5f288ec`)

### Documentation
- **prompt**: sync task_keep_waiting, pin_artifact, routine model fallback, and distributed ASR settings (`40ecb4389`)
- **site**: add brand disambiguation and license alignment across README, site FAQ, and llms.txt (`246c4d53f`)

### Maintenance
- bump version to 0.3.240 (build 633) (`fea018328`)
- bump version to 0.3.239 (build 632) (`d6f6762b4`)
- bump version to 0.3.238 (build 631) (`a21ae4717`)
- bump version to 0.3.237 (build 630) (`331580662`)
- **build**: add host-wide heavy-slot limiter and fix android-gradle lock priority (`bb624d9b2`)
- bump version to 0.3.236 (build 629) (`1c332752a`)
- **stress**: add cross-machine sync stress and chaos injection framework (`332c64ef9`)
- bump version to 0.3.235 (build 628) (`f5ca0f3e0`)
- bump version to 0.3.234 (build 627) (`7b3fa9448`)
- **deps**: sync pebble-kit@c33a963 generated Apple/Web desktop mirrors (`6e1c8f280`)
- bump version to 0.3.233 (build 626) (`900de9e52`)
- bump version to 0.3.232 (build 625) (`1395fec12`)
- bump version to 0.3.231 (build 624) (`1afa258e7`)
- bump version to 0.3.230 (build 623) (`4120e3a22`)
- bump version to 0.3.228 (build 621) (`736663f9b`)
- **deps**: sync pebble-kit@0cfdcd9 and desktop error code mappings (`19f5947a3`)
- **android**: match unmerged dragHandle semantics in AttachmentBottomSheetTest (`60dcf812a`)
- **harness**: isolate host pi models.json and codex PATH in catalog test (`4e682c63f`)
- bump version to 0.3.225 (build 618) (`4d4114596`)

## [v0.3.224] - 2026-12-31

### Features
- **android**: trigger composer predictions on demand with 350ms debounce and dedup (`9335f44ed`)
- **hub**: on-demand composer prediction trigger and auto thinking downgrade (`5c3187b31`)
- **apple**: trigger composer prediction on-demand when viewing active chat (`0ffd79f9e`)
- **web**: trigger composer prediction on demand with debounce and dedupe (`17258fda5`)
- **android**: unify chat 6/12/22dp spacing rhythm and L1-L4 card tiers (`5fe30b7da`)
- **web**: unify chat 3-tier spacing rhythm (6/12/22) and 4-tier card hierarchy (L1-L4) (`9dc0b64de`)
- **apple**: converge chat stream spacing (6/12/22pt) and L1-L4 card hierarchy (`571d542ff`)
- **android**: implement Plan A on-device owner auth and join approval anti-hang (`91373854e`)
- **web**: implement Plan A owner-auth PIN fallback and Mesh join approval anti-hang (`c9d4336ac`)
- **apple**: implement Plan A on-device owner auth and Mesh join approval anti-hang (`56701841a`)
- **channel**: enforce Plan A on-device owner auth and PIN lockout across sensitive endpoints (`4dd03f5fb`)
- **apple**: adapt width-driven layout, state preservation, and keyboard avoidance for iPhone Duo (`40115437a`)
- **routines**: structured model fallback metadata and localized client hints (`aeb009a36`)
- **android**: render task attribution and structured terminal states on stall cards (`e676e95b4`)
- **web**: render task attribution and structured terminal outcomes on stall cards (`004c00c5a`)
- **apple**: render structured stall card terminal states, task attribution, and 9-locale i18n (`b1f6c7c13`)
- **watchdog**: structured stall card terminal semantics, long-command thresholds, and task_keep_waiting closed loop (`edf1caa9d`)

### Bug Fixes
- **voice-asr**: forward non-owner test patches via mesh to ownerHostId (`0e5809661`)
- **apple**: align takeover_progress resolvedActionId and distinct-turn auxiliary spacing (`5f548d342`)
- **hub**: deduplicate composer predictions and preserve on silent internal wakeups (`cf25cc442`)
- **apple**: align composer ghost prediction text and action buttons (`16ad26cd2`)
- **android**: fold long streaming prose live and carry over expand state (`c76299cef`)
- **apple**: fold long live streaming prose at 240pt with atomic expand carryover (`f9f54b23f`)
- **web**: fold streaming prose at shared threshold with atomic expand carryover (`24c1e2d01`)
- **hub**: preserve pre-turn session LastActiveAt before user message append for cold-turn fallback (`23018edb2`)
- **apple**: flatten BotInfoSheet, RootView, and RootWideWorkspaceView to stay within iOS stack budget (`674d9758a`)
- **ios**: flatten StageTaskTimelineScrollView and tighten nativecheck onDisappear/ratchet guards (`d5c980659`)
- **ios**: flatten MessageBubble views, wrap contextMenu modifier, and stabilize thumb strip IDs (`df3a0fbfe`)
- **apple**: resolve iPhone Duo Stage sheet, Inspector overflow, BotInfo draft, and Settings overlay regressions (`09ebabe8d`)
- **ios**: flatten ChatView body, unify ChatSheetRoute, and deduplicate onChange observers (`9d9ea6234`)
- **ios**: fix outbox/pasteboard/crash-frame issues and flatten high-risk SwiftUI views (`c9a5611ee`)
- **ios**: flatten ChatComposerView body and unify composer sheets (`1203403f8`)
- **harness**: align routine model preflight and catalog validation across all harnesses (`ead515046`)

### Refactoring
- **apple**: flatten cross-bot collab expanded view into unified light container (`96e22e6a7`)
- **android**: flatten expanded cross-bot collab fold into unified light container (`1fcd2f521`)
- **web**: flatten cross-bot expanded fold row to unified light container (`13f12b3a7`)

### Documentation
- **design**: codify 3-tier chat spacing (6/12/22) and 4-tier card system (L1-L4) (`9b85c6b59`)

### Maintenance
- **hub**: avoid wall-clock drift in compact_context_3tier_test (`51b430fb8`)
- **deps**: update pebble-kit to ed373fb (`0327af076`)
- **diaglog**: sync Apple PebbleDiagnosticsLogger from pebble-kit (adfb6eb) (`e9a911ea6`)
- **i18n**: update collabCount to 条协作/則協作 across all platforms (`4812099fa`)
- **diaglog**: sync PebbleDiagnosticsLogger from pebble-kit (adfb6eb) (`e90d3b361`)
- **desktophost**: measure /api/settings non-blocking budget after /api/meta ready (`babfadbd2`)
- **nativecheck**: guard Apple view stack budget, single sheet, lifecycle observers, and contextMenu ViewModifier (`173ddc500`)
- **i18n**: reconcile stall card terminal keys into canonical i18n/*.json (`9d7769564`)

## [v0.3.215] - 2026-12-31

### Features
- **ripple**: align prompts, skill, docs, and clients with >=3 parallel Ripple default (`fa29bc373`)
- **ripple**: promote core MCP tools, batch start, member dependsOn, and multi-repo land/close (`b05fd66c2`)
- **voice**: distributed ASR, shared vector index, and remote model control (`e07798cc7`)
- **tailscale**: host system Tailscale reuse and minimal mobile WAN boost in 4x10 settings (`32c11bda5`)
- **android**: add preset template strip to new routine editor (`2cb7128cd`)
- add workspace pinned artifacts sync and cross-client xlsx preview (`77fdeef05`)
- **chat**: add multi-select merged forward and copy across Go, Web, Apple, and Android (`6f1c07b59`)
- **chat**: redesign mobile attachment sheet with camera, recent photos, and action list (`14deec9c8`)
- **composer**: proactive predictions, cross-node sync, and 3-client bg-model guidance (`0f105db08`)
- **compact**: adopt 3-tier watermark default strategy and real-TTL on_cold rollover (`bb3e60979`)
- **scheduler**: auto-fallback unavailable routine models and alert on failure (`b83d111cb`)
- **web**: add preset template strip to new routine dialogs (`492bf39fb`)
- **apple**: add built-in preset template strip to new routine editor (`0bac3fc35`)

### Bug Fixes
- **site**: expect 2 Pebble version matches in demo/panels.js (`7fa953ff1`)
- **batch-merge**: wire VoicePolishModels in Apple test runner and memory i18n namespace in VoiceTab (`a39d4fe37`)
- **apple**: eliminate race in VoiceInputTests background polish check and use withLock in async SystemSpeechEngine (`4d0d5f8f7`)
- **ripple**: trim core MCP descriptions within budget and pass landToMain in 409 land conflict test (`0a26ee36b`)
- **apple**: decouple LiveActivityTakeoverPlanner from iOS-only PebbleActivityAttributes (`86e9152ad`)
- **dream**: render auto-applied global rules as independent per-item cards with demote and revert actions (`0b4f21be9`)
- **state**: use _txlock=immediate on writer SQLite DSN to prevent Windows SQLITE_BUSY (`f3ee9e4fc`)
- **voice**: overhaul voice capture, gesture state machine, progressive ASR, and non-blocking polish (`3e9a13189`)
- **takeover**: show real bot/sub-bot avatar on Live Activity and dismiss immediately on revoke (`8006c9528`)
- **desktop**: sync pebble-kit@3aead7b, stop background thumbnail/audio capture, and gracefully handle locked/asleep displays (`22e2e3e7d`)
- **tasks**: avoid subagent false stall alerts and sanitize stall card copy (`d007539ae`)
- **site**: flush download and outbound analytics instantly via sendBeacon (`9e83fa933`)
- **hub**: guard task wake nil dereferences and align silent task tests with wake guardrail (`0768fc7d1`)
- **chat**: align forward target bot order with main chat list across Apple, Android, and Web (`84a685da7`)
- **compact**: resolve 4 P1 bugs and 3 P2 defects in compact_context (`40d827969`)
- **chat**: keep subtask branch cue inline with wrapped metadata across Apple, Android, and Web (`1b7cb3c10`)

### Performance
- **android**: isolate voice audioLevel from composer state and defer ActionCard allocations (`68f24dce3`)
- **apple**: vectorize voice DSP/WAV hot paths, zero-copy VAD tap, gate callbacks, and fix CustomAPI data race (`4e447b285`)
- **web**: avoid redundant copies and use Int16Array in voice WAV encoding (`9b8fb66f8`)
- **network**: avoid peer request clones and full fleetPeerObs map copies (20261231e) (`87c7d454b`)
- **storage**: avoid O(N) diskSnap lstat scans in ReadIndexFor and prepare full GetEventsBatch query (`68f6d2ad0`)
- **hub**: memoize per-call git probes in planRippleMembers and UpdateRipple cleanup (`1d977b081`)

### Refactoring
- **settings**: align 4-scope 10-tab IA across Web, Apple, Android, and host API (`29dc66e5c`)

### Documentation
- **prompts**: enforce anti-drop task dispatch and default land-to-main guidance (`219ede9e4`)

### Maintenance
- **deps**: bump pebble-kit to 646d7ce (`1b64871b4`)
- **channel**: wait for remote live-turn busy state to settle before checking hydrated ComposerPrediction (`ab5671f9e`)
- **desktop**: sync DesktopV2WireCore mirrors and i18n keys from pebble-kit@3aead7b (`447de8472`)

## [v0.3.199] - 2026-12-31

### Features
- **android**: add inline cross-bot collab fold row and live status (`672d5062c`)
- **chat**: soften subtask report messages into plain bubbles (scheme B) (`d58a08af9`)
- **apple**: add inline cross-bot collab fold row with live status and 9-locale strings (`469621369`)
- **hub**: persist and sync ChatMessage.TaskID for cross-bot async tasks (`4fbbf0dbe`)
- **web**: add inline collapsible cross-bot collab bar with live status (`5d769482d`)
- **vault**: add zero-plaintext propose_vault_save approval card across backend and all clients (`07d7277af`)
- **memory**: upgrade Dreaming pitfall loop with sub-bot/routine lessons, project priority index, and auto global rule notices (`ec48a7442`)
- **hub**: enforce wake delivery on dev sub-tasks and auto-carryover unclosed deliverables (`bec137c28`)
- **web**: implement Telegram P0 pagination, read sync, presence, and global search (`e96f273e5`)
- **apple**: add cursor pagination, read sync with presence, and global search (`09a904df8`)
- **android**: implement Telegram P0 pagination, read sync, presence, and global search (`456c254b1`)

### Bug Fixes
- **web**: pause hidden desktop grid reconnects and add jittered backoff (`959452a13`)
- **channel**: retry stale reused keep-alive conn once in warm-route forwarding (`0d521f593`)
- **apple**: break macOS standalone desktop @Observable redraw loop (`e427b00f6`)
- **desktop**: bump pebble-kit to 511472d to stop passive display wake loops (`7011a6eea`)
- **ios**: flatten Stage/Root/Task views and unify fullScreenCover to prevent iPhone 1MB stack overflow (`04499cbb3`)
- **sync**: fix multi-device read sync P0/P1 cursor, SSE guard, HTTP fallback, and rollback bugs (`82ffbdfd8`)
- **android**: reset pagination loading flags on coroutine cancellation (`3b10cc88c`)
- **web**: compute pagination merge synchronously and rollback failed read cursor (`df1c82770`)
- **intranet**: eliminate proxy/forward data races and reduce allocations (`f00faa3fa`)
- **mcp**: slim propose_vault_save schema and update core ceiling (`676ff78e1`)
- **cli**: wait for status cache prewarm on shutdown and avoid version global mutation in test (`04a3f6f1b`)
- **browser**: protect live headed sessions and active temp profiles from auto-connect and cleanup (`28060e972`)
- **eventlog**: eliminate Negentropy infinite loop on superseded durable.lease compaction (`a9d0ac715`)
- **sync**: prevent eventlog cursor poisoning and disappearing streaming replies (`0b687de3b`)
- **tunnel**: harden cellular dialing fallback and localize connection errors across clients (`4935b67eb`)
- **i18n**: normalize and localize thinking levels across all clients and options wire schema (`1bede6de9`)
- **apple**: avoid duplicate win variable in ChatSearchTests (`8310a999b`)

### Performance
- **android**: stabilize LocalMarkdownImagePreviewHandler and lazily build gallery lists (`ea6e82c2a`)
- **apple**: cache ISO8601DateFormatter and avoid UTF-8 copy in normalizeComparableUTC (`125684a98`)
- **durable**: update SQLite step caches incrementally post-commit (`3f0d215b4`)
- **hub**: reuse prebuilt project context in prompt builders and skip cfg copy for non-opencode turns (`a93ae5802`)
- **apple**: hoist ActionCardView sysCardCopy, guard read-state poll writes, fix global search load-more race (`7b699d343`)
- **storage**: batch suppressed ID writes, fast-path small index removals, precompute dream priority tiers (`93c3e93ab`)
- **hub**: avoid full vault scan in proposal check and cache carryover git probes (`5d4d61a17`)

### Documentation
- **prompt**: restore anti-refusal and hard security redlines in PEBBLE.md and pebble-setup (`99aeca140`)
- **prompt**: sync list_devices/revoke_takeover Core MCP list, global permission & peer folder policy, and positive login wording (`343fa4284`)
- **rules**: add heterogeneous dual-node multi-round sync convergence gate (`4c3f098f9`)

### Maintenance
- **deps**: bump pebble-kit to 50def04 (`3ed5f97f6`)
- **i18n**: sync 7 cross-bot collab keys across canonical i18n and all 3 clients (`761993180`)
- **apple**: remove stale suppressedFooterTaskId arg in BubbleFoldLayoutXCTests (`6ec46cca5`)
- **deps**: bump pebble-kit to 8c835b9 (mesh/mediaqueue perf) (`8fefa7d3c`)
- **pebbleapi**: include CapVaultPropose in computer_use capability test (`9248e4a88`)
- **android**: update MemoryModelsTest MEMORY_KINDS count for lesson (`197473cbb`)
- **i18n**: unify Telegram P0 strings across Web, Apple, and Android (`939a9e61d`)

## [v0.3.183] - 2026-12-30

### Features
- **chat**: align image preview gallery with Telegram across Web, Apple, and Android (`a6031fe55`)
- **chat**: add cursor pagination, mesh read-sync, presence push suppression, and global search (`9702aa1a8`)
- **ui**: exclude cross-bot collab tasks from sub-task views across Web, Apple, and Android (`9dc0bd9a3`)
- **hub**: default cross-bot async wake, fix steer replies, exclude collab from subtask counts (`84f2ed794`)
- **chat**: simplify user message bubble status subscripts across web, apple, and android (`6aaa9cb04`)

### Bug Fixes
- **apple**: resolve image gallery build errors and add contract tests (`bfdf07be2`)
- **push**: sync CAS invalid push token clears across mesh and dedup identical upserts (`92500023a`)
- **memory**: use ProjectID owner key for ScopeProject dismissal check in candidate promotion (`2ee6c165f`)
- **hub**: pass resolved model to auto-compact cliff and window checks (`f1ff476a4`)
- **memory**: guard project dream SUPERSEDE against dismissed items and pass DismissedHints (`82108d356`)
- **state**: split SQLite schema init into tables, migrations, and indexes phases (`5246cd9ba`)
- **apple**: default EquatableTimelineRow.showDeliveryStatus to true and test invalidation (`1b27140f7`)
- **harness**: handle agy empty catalog transient errors and consolidate model resolution across harnesses (`2c81be037`)
- **hub**: guard harness detector hooks with atomic.Pointer to eliminate data race (`70b90037c`)
- **state**: move indexes on migrated columns out of schemaSQL (`5dd44654f`)
- **vault**: sync pebble-kit@49f0794389f0 and enforce vault runtime lock in Hub (`6fe03ff39`)
- **hub**: harden instance locking, CLI isolation, fenced task recovery, and update health confirmation (`2a05961fc`)
- **hub**: make pebble status read-only and guard startup recovery against split-brain (`76921a165`)
- **ci**: deflake Perf20261229b benchmark assertions and raise verify-apple timeout (`a637e72ad`)
- **cache**: hydrate cache window observations and profiles from synced turn_telemetry (`f028ffebf`)
- **scheduler**: clear stale errors on watch skip, guard isolated standby/timeouts, and enrich pi/agy diagnostics (`826fa14b2`)
- **site**: dedupe compare FAQ analytics, persist language switch, and publish .well-known (`9bc1d8c2d`)

### Performance
- **android**: deduplicate gallery loads, evict distant caches, and avoid allocs in markdown image scan (`f6e10c361`)
- **apple**: bound gallery caches, dedupe preload tasks, and fast-path markdown image extraction (`3f59e50ae`)
- **web**: build chat image galleries lazily and coalesce lightbox gestures with rAF (`84e2ec6da`)
- **network**: zero-alloc Linux proc net parsing and pool syncer gzip request buffers (`d55626777`)
- **state**: isolate unread summary cache invalidation per bot and skip small bot filter maps (`b4b9998ad`)
- **hub**: trim allocs in SearchMessages, badge count, and bot_read SSE (`68b014aff`)
- **terminal**: add C++20 NEON/AVX2 SIMD ANSI sanitizer and bump pebble-kit@0614a3b (`c9299fed3`)
- **web**: bound live-turn durable reply scan by anchor and memoize chat cards (20261230f) (`807ddbdfc`)
- **intranet**: pool limited handshake reader, avoid ReadBytes/prefix allocs, fix ErrBufferFull alias bug (`ddd0a1dcd`)
- **state**: batch-prefetch client_msg_id on import and coalesce dedup lookup (20261230f) (`7b5488444`)
- **hub**: deduplicate context message queries and project context build in prepareTurnContext (20261230f) (`c6d78411e`)

### Refactoring
- **tasks**: unify three-stage stall detection, coordinator self-check, and 30m stop-loss (`74657f335`)
- **mesh**: unify WS and Mesh peer capability discovery and worktree RPCs (`f700aa403`)
- **sync**: short-circuit offline mesh live-sync and compact durable lease events (`fc4fcb47c`)
- **tasks**: decouple mesh turn streams with reattach, add phase-aware stall watchdog, and consolidate task FSM (`4c0da78b6`)

### Maintenance
- **deps**: bump pebble-kit to 3dfbb18 (SIMD/DSP + mesh/desktop perf) (`b5a76d720`)
- **deps**: bump pebble-kit to c40c1d5a21ba (fix FFmpeg stream deadlock) (`0a6fb6554`)
- **deps**: bump pebble-kit to 2b9ddc2 (`04fc6c6c7`)
- **ci**: fix quota SWR TempDir cleanup race and web perf benchmark flakiness (`ddca163a9`)
- **site**: auto-sync static site versions to latest public GitHub Release (`7da3d8ac1`)
- **browser**: move TestListLinuxProcFSProcesses to !windows build-tagged test file (`75ecf6262`)

## [v0.3.161] - 2026-12-29

### Features
- **desktop**: bump pebble-kit, add HiDPI gui click/focus, fix remote input wire, and update computer-use prompts (`fea510c71`)
- **android**: upgrade message forwarding to Telegram paradigm (`44d9f479b`)
- **apple**: upgrade message forwarding to Telegram paradigm with v2 structured bubbles (`8eba09b96`)
- **forward**: upgrade web message forwarding to Telegram paradigm and sync 9-locale i18n (`1180d9634`)
- **forward**: upgrade message forwarding payload, single-turn prompt, and warm-route mapping (`59b11efd2`)
- **hub**: add vault auto-reuse receipts, takeover progress cards, and persistent desktop task sessions (`00928fa9b`)
- **android**: add Vault auto-reuse receipt, takeover progress card, and multi-line takeover banners (`171bfeb6c`)
- **apple**: add vault auto-reuse receipt, takeover progress card, and non-truncating takeover banners (`a183438f6`)
- **web**: add 9-locale takeover/vault i18n, vault auto-reuse receipt, takeover progress card, and 2-row non-truncating banners (`3a926bc1c`)
- **browser**: add process-aware CDP auto-discovery and WS-only flat-session support (`1bf908d5a`)
- **android**: implement Vault dedup wizard, manual merge compare, and pre-write interception (`52acb88fd`)
- **apple**: implement Vault dedup wizard, manual merge compare, and pre-write interception (`56f0b258d`)
- **vault**: implement Web dedup wizard, merge compare, pre-write interception, and 9-locale i18n (`7bd703106`)
- **vault**: implement backend dedup scan, merge, atomic ref migration, and pre-write interception (`d834e0f54`)
- **takeover**: add 3-tier login ladder, coordinator takeover revoke, and remote target fidelity (`0fc011106`)
- **hub**: rotate session with divider before /new body and tighten lane dequeue status emit (`2a3f21bee`)
- **apple**: implement takeover 1-step desktop, vault approve, /new body, and exclusive message status (`ebe0b60d1`)
- **web**: implement Slice UI-1 takeover UX, vault approve, /new body & unified user message status (`d0ff2f7de`)
- **android**: implement takeover target lock, vault approve card, /new body fix, and exclusive message status (`7f41ea560`)

### Bug Fixes
- **apple**: use JSONDecoder in HubError vaultDuplicate and register VaultDedupHelpersTests (`1315d8c1b`)
- **ci**: remove API.swift dependency in StoreHelpers and stabilize wake/web perf tests (`f50ef6787`)
- **android**: harden queued outbox lifecycle, handoff controls, edit writeback, and context menu policy (`fd88b0665`)
- **apple**: harden queued lifecycle, handoff actions, edit writeback, and context menus (`9fc4e76ed`)
- **web**: enforce Item 6 queue handoff, cross-device delete retirement, edit writeback & menu alignment (`616d339ee`)
- **vault**: preserve paired login credentials and add one-click vault approval contract (`d5641d4d5`)
- **hub**: make live turn/task hop state authoritative on fresh turns and steers (`4f1ce94ae`)

### Performance
- **android**: eliminate forward UI allocations and preserve forwardedFrom in cache merge (`686e3483d`)
- **apple**: optimize v2 forward bubble parsing, preview snippets, and reconnect timestamp check (`695a77cf0`)
- **web**: bounded forward/reply snippet scan, memoized modal index & forwardedFrom equivalence (20261230a) (`f47be60f2`)
- **network**: run 20261230a pool intranet resp encoder, inline splice/broadcast, cut flow key allocs (`de87dca80`)
- **state**: coalesce message updates and wakeup lease sweep via RETURNING (20261230a) (`739b8132e`)
- **core**: cut forward/warm-route map allocs and duplicate session lookups (20261230a) (`a5d22d5dc`)

### Maintenance
- **hub**: wait past divider millisecond before /new msg3 (`86c470392`)
- **deps**: bump pebble-kit to 674ea41 (`abf6dd754`)
- **perf**: revert t.Parallel() in timing-sensitive hub, harness, and channel tests (`9d492061f`)
- **perf**: parallelize isolated unit tests across 7 packages (`40d7a11da`)
- **hub**: align TestRunDesktopTaskOverrideGuardAndInterrupt with persistent desktop sessions (`155d4fe4b`)
- **i18n**: prune unused legacy user message status keys across all 9 locales (`570d95ba4`)

## [v0.3.156] - 2026-12-29

### Features
- **android**: align global engine defaults, device gates, clamp hints, and coordinator approval (`14c50f167`)
- **apple**: align global defaults, device gates, clamp hints, and approval switches (`d27f3f027`)
- **web**: align global defaults, device gates, clamp hints, and 9-locale i18n (`fa1a015dd`)
- **backend**: link global harness/model defaults, expose device gates & clamp events, and align coordinatorCanApprove (`d5c9ad537`)
- **remote**: align remote env/vault/setup and enable isolated worktree follow-up resume (`5a8abdbcc`)
- **site**: enable PostHog US Cloud analytics and sync site version to v0.3.154 (`fbc0d5ba8`)
- **site**: add bilingual comparison pages for Happy Coder, Conductor, and OpenClaw (`3bda20edf`)
- **site**: unify GEO messaging, split privacy policy, and add PostHog analytics module (`5e0b5ca18`)
- **harness**: add Kimi K3.2 Flash & K3.1 Pro, GLM-5.4, fix GPT-6 Sol cache rate, and sync ACP defaults (`8b30f2b6e`)
- **hub**: auto-deliver non-NO_REPLY wake turns with outbound deduplication (`e25654155`)
- **android**: link global permission mode, follow-global bot setting, and peer directory restriction toggle (`20cbe2f19`)
- **apple**: link global permission mode, follow-global bot setting, and peer directory restriction toggle (`d932dce42`)
- **web**: link global permission mode, follow-global bot setting, and peer directory restriction toggle (`0a4a3c6cd`)
- **backend**: link global permission mode and remote workspace policy matrix (`ee6663e0a`)
- **android**: add peer authorized folders UI and workspace_auth approval card (`ed8df4798`)
- **apple**: add peer authorized folders UI and workspace_auth approval card (`b473eaf46`)
- **web**: add peer authorized folders UI, workspace_auth approval card, and 9-locale i18n (`214f10a2d`)
- **backend**: add remote workspace authorization, approval unblock retry, and device discovery (`cb2eb1a85`)

### Bug Fixes
- **hub**: snapshot pending task wakes synchronously during startup recovery (`77ab30088`)
- **hub**: reset cross-bot hop counter per turn and strip PEBBLE_HOP from pooled processes (`ebd64bcc7`)
- **hub**: apply pricing cliff cap to context-limit fallback and include sysPromptAppend in fresh prefix_hash (`663592dac`)
- **hub**: preserve shared USER.md fallback for workspace-less agy turns (`a7603ee1a`)
- **memory**: pass projectID to ScopeProject IsDismissed and drop unused dream params (`f140bd7b4`)
- **mesh**: harden QUIC idle timeout, turn/SSH keepalives, and WAN degradation reporting (`00576d073`)
- **channel**: confirm idempotent cross-node forwards after uncertain outcomes (`256cb4023`)

### Performance
- **test**: parallelize 19 isolated slow unit tests across 6 packages (`5dc754a4e`)
- **android**: keep streaming prewarm trigger stable and match full streamCache (`08c7189e6`)
- **apple**: bound unclosed '<' scan and single-pass bare HTTP prefix check in MarkdownInline (`d784dd201`)
- **web**: incremental markup fence lexer & reuse confirmedIds in chatOutbox (20261229f) (`72317261b`)
- **network**: run 20261229f pool fixed-length sync reads and trim adaptive transport lock/parse overhead (`d379c7528`)
- **state**: coalesce wakeup/rotation updates via RETURNING and fix failed-wakeup reindex bug (20261229f) (`968ad2495`)
- **mcp**: zero-alloc aggregator cache/policy/SSE fast paths and lock-free read-only catalog cache (20261229f) (`b9c5ce668`)

### Refactoring
- **hub**: unify user-facing turn delivery and post-outbound tool rule (`c485d239c`)

### Documentation
- **rules**: add product config and cross-node consistency iron laws (`3a5c6b262`)

### Maintenance
- bump version to 0.3.153 (build 546) (`03f9768fd`)
- allow bounded poll sleep in tunnel bench and resolve symlinks in mesh security test (`17d71cf1d`)
- **deps**: bump pebble-kit to 0fbc378 (`1de431b93`)
- **mcp**: isolate HOME in TestMain to avoid host MCP config leakage (`e123c3cda`)
- **hub**: fix reconnect orphan race in remote receipt test and relax wake poll ceiling (`78ef59eaa`)

## [v0.3.148] - 2026-12-29

### Features
- **composer**: auto-convert long pasted text to .txt/.md attachments across all clients (`3c59c667e`)
- **settings**: fix mesh sync breaks, add peerId host proxy, and snapshot impact metadata (`65ed110a0`)
- **rules**: unify full single-injection global rules across all harnesses and add over-length reminders (`f6f781efa`)
- **ui**: strip redundant vendor prefixes for compact model labels with logos (`1f921d3d7`)

### Bug Fixes
- **a11y**: expand macOS Tab ghost-accept button hit target to platformMinHitTarget (`afa3d00e6`)
- **execplane**: preserve active turn stream on EvictTask (`94194dfcd`)
- **hub**: clean cross-bot task titles across clients and harden user-handoff routing guardrails (`7701bd279`)
- **push**: retry transient APNs failures, release failed dedup claims, and deliver explicit/synced outbound alerts (`f0a4f0442`)
- **hub**: strip system wrapper prefixes from titles and fix cross-bot user delivery (`9c0bc0983`)

### Performance
- **buildtest**: cache pebble test binary in regression tools and deflake health probe timeout (`ab5a72320`)
- **android**: keep streaming markdown block keys stable and drop duplicate inline cache (`058a297e7`)
- **apple**: SIMD-style ASCII scan and in-place live turn trimming (20261229e) (`90f4d7da6`)
- **web**: split 11 lazy-only CSS chunks out of eager chat.css (20261229e) (`415c1da03`)
- **network**: run 20261229e cut sha256 hex and multiprotocol candidate allocs (`954eef4b0`)
- **storage**: coalesce message updates via RETURNING, shorten wakeupIdx lock scope, avoid double raw-to-string copy (20261229e) (`2bcfe851d`)
- **harness**: lock-free rpcMux readLoop callbacks and zero-alloc RPC ID parsing (20261229e) (`412287ed2`)
- **web**: speed up countTextLines via indexOf and short-circuit markdown regex scans in detectPastedTextFormat (`0e7308d1b`)
- **execplane**: trim hot-path allocations and redundant tier/harness checks (`d54b3f98e`)
- **web**: split i18n dictionaries into lazy-loaded namespace chunks (`4ac3a35ce`)
- **storage**: add leader-follower group commit and zero-readdir memory hygiene (`1c3744d84`)
- **android**: trim SSE write amplification, wakeup/HID allocations, and ChatScreen lambda churn (`bbb769e34`)
- **apple**: optimize read-receipt scan, bot search, live timeline, and SSE escape bounds (20261229c) (`f4c926de9`)
- **web**: split lazy tasks/desktop-stage CSS and trim snapshot/row hot paths (20261229c) (`3e340236a`)
- **test**: eliminate dead deadline waits in channel and deploy idle tests (`60968efda`)
- **network**: run 20261229c cut gzip/proxy allocs, fix live-sync overflow, trim Registry.Call lock (`b573d9e42`)
- **state**: fingerprint schema init and lazy-prepare Store statements (20261229c) (`742363acb`)
- **core**: trim durable/execplane/hub hot-path allocs and lock contention (20261229c) (`b4ca06d11`)
- **android**: fix code split edge cases and trim SSE/UI/control allocations (`44a2843d6`)
- **apple**: optimize client hot paths with fast whitespace trim, epoch ms compare, and tail outbox lookup (`148a61644`)
- **web**: split lazy-only API modules and eliminate O(n) forwardedBotName lookup (20261229b) (`b9b2ed605`)
- **test**: cache committed git fixture HEAD SHA to skip redundant git rev-parse (`f25cbb41e`)
- **network**: run 20261229b avoid node List clone, pool DERP probe client, and cut channel allocs (`3bb71e760`)
- **eventlog**: stream filtered projection rebuilds, skip non-entity cache invalidation, and lock-free ensureOpen (`deb798720`)
- **hub**: nil-payload SSE fast path & zero-sprintf seed/handoff formatting (20261229b) (`5a5c178bf`)

### Refactoring
- **events**: strongly-type hub/channel/push hot event payloads (`f6c906fb7`)

### Documentation
- **prompt**: sync global USER.md 4k limit, cluster defaultTimezone, composer predictions, and message_bot audience/roster options (`0fdd42767`)

### Maintenance
- **apple**: mark UTF-8 bench fixture with i18n:allow-cjk (`f04389752`)
- **deps**: bump pebble-kit to ee8974c (`ea4b09f2c`)
- **push**: freeze clock in live activity trailing flush tests (`c07807bb1`)
- **deps**: bump pebble-kit to 0ac9173 (`640ec7eaa`)
- **push**: widen live activity tool throttle window under race (`06cbd63de`)
- **deps**: bump pebble-kit to 4521a71 (`131a2ea3d`)
- **deps**: bump pebble-kit to 599ac08 (`66b4b6053`)

## [v0.3.137] - 2026-12-28

### Features
- **chat**: support collapsing long user messages across web, apple, and android (`dffbb42d1`)
- **tz**: cluster defaultTimezone, routine migration, and travel timezone banners across Web, Apple, and Android (`6705b247c`)
- **chat**: support forwarding messages to another bot across backend and all clients (`7518e3783`)
- **vault**: wire standalone OTP auto-refresh and HOTP counter advance on Apple and Android (`8334682da`)
- **stage**: open HTML attachments in minimal fullscreen overlay on mobile viewports (`004a1fb50`)
- **tasks**: add transparent task states, 10m stall alert, and safe restart auto-resume (`0c5471e86`)

### Bug Fixes
- **tasks**: prevent remote mesh stalls, harness idle timeouts, and progress loss (`df01e45dc`)
- **hub**: record accurate remote-brain task context receipts (`2a5f0dae9`)
- **hub**: track per-bot compaction cursor in project dream (`6f5d5f044`)
- **compaction**: enforce cliff-capped gate thresholds and context-receipts ACL (`6cc16a1fa`)
- **apple**: default EquatableTimelineRow.canForward and update PebbleMacTests (`952d2ea40`)
- **steer**: prevent reply stall and loss across hub, harnesses, and clients (`7c283a08f`)
- **messaging**: prevent cross-node duplicate send execution and deduplicate clientMsgId across backend and clients (`38039a8d1`)
- **stage**: recover cross-node media on demand and open HTML attachments in Stage tab (`9f5246483`)
- **ios**: unblock remote desktop fullscreen top pill taps on iOS (`61942bc7c`)
- **ui**: adopt OKLCH hue-locked bot palette across Apple, Android, Web, and site (`ffacdb2fd`)
- **desktop**: bind remote desktop and terminal keyboard bars strictly to actual soft keyboard (`2a0798755`)

### Performance
- **android**: add streaming markdown block cache, incremental code highlight, and state slicing (`1b9bb8300`)
- **apple**: add LRU caches, pre-grouped streaming segments, and math prewarm (`e36446d43`)
- **web**: defer non-initial feature CSS and lazy-load TravelTimezoneBanner (`8f8b12b9b`)
- **test**: share git template fixtures and harden async wait in channel/project tests (`206c146b8`)
- **network**: run 20261229a single-encode ws fanout and syncer lock/alloc refactor (`b1f31ff07`)
- **storage**: project memory_docs metadata for zero-disk hygiene scans (`cd856ed77`)
- **hub**: typed task_chunk/task_tool_use SSE fast path & tasksMu RWMutex (20261229a) (`9757c6e79`)
- **android**: bucket YAML keywords, zero-box LaTeX args, and O(n) agent_reply ordering (`ba92f9dcf`)
- **apple**: use Substring keys in MarkdownMath and reverse durable reply scan (`6342ff012`)
- **web**: fix U+0130 matching and speed up highlightMatchesInHtml (`5d0e6b505`)
- **buildtest**: skip dial retry backoff in CLI update auth test and include *_test.py in pre-push (`44718081e`)
- **network**: pool WS frame buffers, run one ProxyConns leg inline, and avoid demoting direct mesh on caller cancel (`50a7db886`)
- **memory**: batch scope hygiene lookups and reuse loaded items in forget path (`84c5bceeb`)
- **core**: eliminate task progress hot-path allocs, fix UTF-8/CJK boundary bugs, and speed up prediction helpers (20261228f) (`79618ebf3`)

### Maintenance
- **deps**: bump pebble-kit to 5cc2886 (`b9aaa5150`)
- **apple**: use 24-line user bubble fixture to exceed desktop height growth margin (`24cd65250`)
- **hub**: anchor newCacheTestHub clock to current UTC time (`19e5c4660`)
- **hub**: use wall-clock time in TestUniversalCompactCheckpointSessionDeferAndPrivacy (`0062614c8`)
- **hub**: anchor hub test clocks to current UTC time to avoid 30-day window expiry (`4f7a746a2`)
- **apple**: pass bubbleText and OKLCH palette fields in forwardable row tests (`dd95dce6c`)
- **libbothub**: widen tunnel race grace windows for -race CI stability (`faff586f3`)
- **deps**: bump pebble-kit to 6859c11 (`6f6b415f6`)
- **sync**: sync pebble-kit 460b869 Apple stage chrome and decorative overlay fixes (`f3a8f2eac`)
- **ui**: align Apple and Android theme tests with OKLCH bot palette (`54f0ab33b`)

## [v0.3.129] - 2026-12-28

### Features
- **composer**: add composer predictions MVP across hub, web, apple, android, and site (`3c5f6b738`)
- **ux**: phase 2 — deduplicate slash/@ menus, clarify wakeup entry, collapse routine advanced form (`f95660f53`)
- **ux**: phase 1 — preserve core nav/status across detail levels, clean bot settings, always show context dividers (`40bfccf04`)
- **memory**: cross-layer dreaming dedup, global consolidation, and default all-scope UI (`4d848c891`)
- **roster**: add on-demand list_bots MCP tool, roster view, and remove /api/status alias (`d9ff8baab`)

### Bug Fixes
- **web**: map Unicode case-fold offsets in chat search highlighting (`18b468775`)
- **chat**: prevent expand/collapse click failures after forms and secondary pages across Apple, Web, and Android (`82112169f`)
- **web**: read targets and projects fields in ActionCardSettings (`009055d90`)
- **scripts**: seed turn_telemetry in regression sandbox and guard stale worktree test binary (`e567b4609`)
- **hub**: silently queue task wakes when main session is busy with stuck fallback notice (`bf6bbc53b`)
- **security**: harden cross-node isolation, remote path checks, and cmd.Dir validation (`8447f2291`)
- **hub**: deduplicate task terminal receipts, harden wake races, and refresh harness caches (`c38a525f5`)
- **i18n**: localize routine failure and auto-heal messages across web, apple, and android (`e03997efb`)
- **serve**: eliminate 3789 port race during upgrade and graceful drain (`26544afb6`)
- **syncer**: trim candidate IDs in join merge plan and cancel sibling peer calls on error (`84e2c141d`)

### Performance
- **android**: cache inline close bracket, distant gt, and cross-newline math scans (`9c8a8dfe6`)
- **apple**: eliminate O(n^2) same-line paren rescans, memchr HTML close tags, and clear math cache (`65f65460f`)
- **buildtest**: shorten desktophost reuse test grace, parallelize safe host tests, and adapt android lock poll backoff (`24c5ea5b5`)
- **network**: coalesce tailcat read timestamp stores, fix Forward/ServeForward ctx leaks, and use RLock in node WS lookups (`4786c2964`)
- **state**: add partial collab message indexes and rewrite ListCollabMessages as bounded UNION (`ccc989981`)
- **core**: prefilter ACP command cache notifications and eliminate Pi available-models slice/map churn (20261228e) (`eb36cd139`)
- **buildtest**: parallelize channel tests, scale stress in -short, deflake terminal & R21 tests, dedupe pre-push pairing check (`96663cbc1`)
- **android**: single-pass details close scan, cached pipe indexOf, and unclosed angle guard (`1960e523d`)
- **apple**: slice-based math rendering, fix nested frac splitting, and memchr SyntaxHighlighter.findASCII (`bcaad85fc`)
- **web**: track streaming code fence lex state incrementally to avoid O(N^2) re-highlighting (`9f7948ff3`)
- **storage**: batch compaction anchor lookups and prefilter JSONL scans (`8617e73b1`)
- **core**: fast-path live_usage SSE encoding, replace card URL regexes with zero-alloc scanners, single-pass Pi/Codex delta parsers (20261228d) (`55a7f6eda`)
- **buildtest**: parallelize slow channel and sandbox tests, fix index.lock race (`0a66ca7e1`)
- **android**: fix details stream cache thrashing and use intrinsic scans (`993743caa`)
- **apple**: single-pass UTF-8 link/HTTP prefix checks and ASCII preview find fast path (`5db0bf4f3`)
- **web**: optimize upsert/stream hot paths and fix entity-safe find highlighting (`2c812e961`)
- **syncer**: pool chunked JSON reads, reuse PUT response buffers, and cancel sibling transfers on error (`e5b8a83dd`)
- **storage**: scope durable cache invalidation, reuse memoryDocWriter, and use row-value seek in compaction blocks (`982143001`)
- **core**: fix cacheMissedSSEWires index shift, fast-path SSE/resync frame encoding, and drop roleHeaderLineRe (20261228c) (`a232dcc1b`)

### Maintenance
- **deps**: bump pebble-kit to 0543243 (`6d81ce1c6`)
- **site**: sync website version to v0.3.126 (`30f7188f3`)
- **memory**: backdate fixture mtimes past Linux racyMtimeWindow in diskCache tests (`e6cedcaf0`)
- **android**: disable shared Gradle/Kotlin daemons and serialize builds via host lock (`a0ead53b4`)
- **apple**: sync generated pebble-kit 460b869 stage chrome & mesh mirrors (`1449d2823`)
- **terminal**: annotate intentional PTY settle sleep for archcheck (`73594f423`)
- **deps**: bump pebble-kit to cb1c4ef (`29d5aa0d2`)
- **syncer**: synchronize sibling request startup before failing in cancel tests (`784713a96`)
- **deps**: bump pebble-kit to cd4b67e (`4ef6f4a2c`)
- **ci**: fix git author in mirror ETag test and FaultProxy bytesDown race (`3632751cd`)

## [v0.3.121] - 2026-12-27

### Features
- **mesh**: add macOS IPv6 TUN diagnostics and surface IPv6 optimization hints across Web, Apple, and Android (`efd97e681`)
- **conn**: add structured auth/tunnel error contract and Idempotency-Key mapping (`b7d3489bd`)

### Bug Fixes
- **apple**: remove invalid BotStatus.sessionId fallback in liveUsage handler (`9ed9f5965`)
- **ui**: prevent quota action pill wrapping and align button heights across Apple, Android, and Web (`1395bb2e6`)
- **hub**: wire SetLiveTurnAfterMessageID in turn_pipeline invokeHarness (`bc39c6713`)
- **channel**: prevent shutdown drain hang, block reusing draining host, and honor mesh direct cooldown (`f607efe6a`)
- **desktop**: preserve connect route, emit first_frame_proxied after write, and sync pebble-kit e288753 (`189a2f0e2`)
- **conn**: address w4-conn review findings across Apple, Android, and tunnel FFI (`88af0c0c6`)
- **apple**: use AppKit click bridge on CodeCard header to avoid stuck SwiftUI gesture recognizer (`ee417fcad`)
- **harness**: normalize ACP/dsh models against live catalog and reset model on task harness fallback (`3ea1da57f`)
- **hub**: harden mesh workdir auth, validate harness cmd.Dir, and suppress busy wake failure bubble (`b02d73bac`)
- **chat**: show optimistic sending state for image and file messages across Web, Apple, and Android (`ff1b97382`)
- **apple**: invalidate Equatable chat rows and dock on dark mode switch (`272427150`)
- **apple**: restore generated PebbleStageChromeLayout.swift to match pebble-kit 8496719 (`76aee49d7`)
- **harness**: retry transient ETXTBSY in binary probes and process starts (`c4cd37e33`)

### Performance
- **buildtest**: replace sandbox polling forks and parallelize mirror stress setup (`a064b92a7`)
- **android**: intrinsic tag reverse scan, overlay min-ts fast path, and Compose key/modifier stability (`3698146c6`)
- **apple**: eliminate O(n^2) unmatched paren and multi-backtick rescans in MarkdownInline (`b1ff732f5`)
- **web**: eliminate O(n^2) agent_reply visibility scan, zero-alloc fence check, and tilde highlight fix (`3a0d9e878`)
- **syncer**: slice absTarget in symlink walk, trim merge plan allocs, and close non-conn mesh streams (`bd9e53e50`)
- **state**: rewrite OR cursor predicates to row-value/bounded index seeks (20261228b) (`b43bb3427`)
- **core**: fast-path SSE replay encoding and zero-split harness model parsers (20261228b) (`5848ee426`)
- **buildtest**: deduplicate static-check caches and merge sandbox python spawns (`efa81469e`)
- **android**: bound anchor href quote scan, eliminate O(n^2) unmatched paren rescan, and use indexOf intrinsic in indexOfTagIgnoreCase (`00fcbb41c`)
- **apple**: add in-place bounded stream appends, detach CoW dicts, and trim view/search allocs (`5e63afc6b`)
- **web**: index timeline overlays, fallback sync matching, and fence closing checks (`5e7907ccf`)
- **syncer**: add XML escape fast path, pre-size join merge plan maps, and avoid url.Values allocs (`f4dbdbed3`)
- **state**: add ASC routine_runs indexes, rewrite routine latest/error queries, and match partial harness_bindings index (`f0c8bfdcc`)
- **core**: eliminate hot-path allocations in memory, hub, execplane, and harness (20261228a) (`601d639ec`)
- **checks**: parallelize i18n ref scan, cache stripped source, add regex prechecks (`5266d1f1e`)
- **android**: break early on unclosed unsafe tag without '>', track missing backtick runs, and add ASCII fast path to findMatchRanges (`d3b196456`)
- **apple**: eliminate table link scan, task-id string allocs, ForEach copies, and out-of-order insert CoW (`98bab54fc`)
- **web**: cache tool chip labels, drop redundant plan dep and render-path allocations (`6ffe9954d`)
- **syncer**: stream WebDAV PROPFIND XML via buffer pool and add fast paths for escapeWebDAVPath and sanitizeHostTag (`25907c0e9`)
- **state**: index messages(session_id, id DESC), routine_error_acks cursor, and ripples ASC tiebreakers (`87c0dacfe`)
- **core**: eliminate split/join/lower allocations in harness and hub hot paths (20261227e) (`f78da21ec`)
- **hub**: eliminate path/key allocations in clean card payload URL validation (`bad7a80a6`)

### Refactoring
- **clients**: unify structured 401 silent-reconnect gate and ProfileRouteHints v2 (`d16fea3e7`)

### Maintenance
- **deps**: bump pebble-kit to 5185d0c (`24d7414fd`)
- **apple**: align MessageOutboxXCTests pushIncoming assertions with pure outbox projection (`278ad41f8`)
- **rpl_1798368010866_762275ed**: land @w8-stats - @w8-stats (`1b12b4405`)
- **deps**: bump pebble-kit to 37a532c (`850eb695b`)
- **rpl_1798368010866_762275ed**: land @w6-outbox - @w6-outbox (`e9bde19e6`)
- **rpl_1798368010866_762275ed**: land @w7-projects - @w7-projects (`0104fe6b0`)
- **rpl_1798368010866_762275ed**: land @w1-turn - @w1-turn (`eb8600b36`)
- **rpl_1798368010866_762275ed**: land @w2-sync - @w2-sync (`ad6147bac`)
- **rpl_1798368010866_762275ed**: land @w5-harness - @w5-harness (`316a402bc`)
- **rpl_1798368010866_762275ed**: land @w3-tasks - @w3-tasks (`10ad9e40e`)
- **android**: deflake wall-clock speedup assertions in R25/R26 perf benchmarks (`50933ced9`)
- **deps**: bump pebble-kit to 8496719 (`a3c7cf819`)

## [v0.3.111] - 2026-12-27

### Features
- **compaction**: make T1->T2 distillation atomic in SQLite and cache (`31a061b93`)
- **mesh**: wire native network-change callbacks on Apple and Android hosts (`7bc19b51b`)

### Bug Fixes
- **hub**: retain frozen task prompt on completion for follow-up turns (`86f9f162e`)
- **hub**: restore frozen prompt receipt flag and bound terminal-only eviction (`0386470bf`)
- **memory**: harden dream compaction cursor, deferred project pass, and rows.Err diagnostics (`09821b52e`)
- **voice**: unify Apple hold-to-talk gesture, fix unfocused release commit, cold-start race, and Android offline intent (`64cd22e3d`)
- **chat**: deduplicate sending outbox bubbles across legacy backends and SSE/HTTP races (`524d38d34`)
- **apple**: fix remote desktop keyboard lag/auto-dismiss, top pill double safe-area inset, and black canvas letterbox (`19f6658af`)
- **apple**: stub ClientDiagnosticsLogger in MacSingleInstanceGuardTests (`5760ca980`)
- **net**: add silent reconnect gate and idempotent 504/502 sendMessage retry across Apple, Android, and Web (`2f30e4149`)
- **mesh**: filter auto-follow targets with cooldown, classify QUIC 1028 as unreachable, mark macOS clean exit (`a143a1474`)
- **syncer**: preserve short-read errors and peek 1 byte in readBoundedBody (`2b8a8d144`)

### Performance
- **guards**: parallelize i18n sync check and add keyword prechecks to static guards (`aa084fa7b`)
- **android**: eliminate O(n^2) unclosed unsafe tag scan in sanitizeHtml and make isNoReplyMarker zero-alloc (`1931f4b43`)
- **apple**: eliminate remaining ForEach copies, string task keys, tool list double-alloc, and linear bot lookups (`12baf6ed8`)
- **web**: binary-search live insert index, single-pass placeholder match, lazy-clone state maps (`2b2587755`)
- **network**: pool gzip buffers, tune sync HTTP pool, fix h2c retry, and trim OnNetworkChanged allocs (`0370ae33c`)
- **state**: cover routine_runs prune window, migrate/pin sessions legacy_ts index, and merge IncrementInFlightRunRecovery RETURNING (`2d90b3fbf`)
- **core**: eliminate hot-path split/marshal allocations in hub and harness (20261227d) (`9aec09e56`)
- **scripts**: replace redundant python3 spawns in ui-regress.sh with pure bash helpers (`124779c04`)
- **android**: eliminate O(n^2) scans for unclosed link/image parens and sqrt brackets (`afa6576dc`)
- **apple**: eliminate ChatView/Markdown copy allocations, task-id strings, and collab merge CoW (`78eb3d39d`)
- **web**: avoid double multiline code highlights, binary-search overlay mapping, lazy-clone state maps (`c22994f7d`)
- **syncer**: preallocate bounded HTTP body reads and reuse default sync http.Client (`a642fecf6`)
- **state**: replace context_receipts NOT IN prune with scalar OFFSET seek and merge ClaimWakeupForDelivery PK lookup (`58ebe69f3`)
- **core**: eliminate placement JSON round-trip, tool summary allocs, and ACP config unmarshal overhead (`9c227ebac`)
- **scripts**: parallelize e2e unittests in pre-push and trim sandbox overhead (`645f36bc5`)
- **android**: eliminate O(n^2) scans in YAML/TOML highlight, markdown table check, and unclosed inline math (`ecee62b74`)
- **apple**: add memchr CRLF normalizer, inline UTF-8 fast paths/LUT, and memchr findByte (`e626dd8a3`)
- **web**: skip empty-outbox allocations, lazy-encode HarnessIcon SVGs, avoid preFetchIds temp arrays (`2e75ac1f1`)
- **state**: index pending_task_wakes order and pin routine_runs legacy ts check to partial index (`091ba41c1`)
- **core**: move SSE ring encoding outside subsMu and eliminate []rune/Fields allocs (`d82b6dca6`)

### Documentation
- **prompt**: sync structured compact_context fields (goal, confirmedDecisions, activeErrors) (`99e4819a6`)

### Maintenance
- **deps**: bump pebble-kit to 9221ff1 (`a56b67714`)
- **apple**: wire MessageOutboxStore and ChatHistoryCache into contract test runner (`1f9d27100`)
- **deps**: bump pebble-kit to 0c297de (`0f7e0a399`)
- **deps**: bump pebble-kit to 01a08bf (`2c1ab5305`)

## [v0.3.105] - 2026-12-26

### Features
- **mesh**: unified backoff, proactive QoS demotion, roaming reset, and cooldown recovery (`e4bedc58a`)
- **mesh**: add indirect LAN grace window and primary peer preference (`645f4aadd`)
- **android**: persist failed chat messages in outbox with retry and attachment re-upload (`b2eb391a1`)
- **web**: preserve failed chat/subbot/ripple messages with outbox retry (`d02d736a2`)
- **apple**: retain failed messages in persistent outbox with retry and 410 attachment recovery (`afbb5419f`)
- **chat**: add clientMsgId idempotency, attachment_expired error code, and retry i18n keys (`4a4ffd0c1`)
- **avatar**: sync pebble-v37 amber preset and golden fixture across Apple, Android & Web (`dbbaaf858`)

### Bug Fixes
- **scripts**: validate sleep_ms input and force base-10 parsing (`14708ff03`)
- **apple**: assert HubStore.sendRequestTimeout directly under CAS prefix mapping (`7d724de55`)
- **state**: sync remote-owner session telemetry and exclude forced cold resets from negative_savings (`1e8bfdaae`)
- **timeline**: anchor live turn after mid-turn cards across backend and all clients (`b00c04b39`)
- **web**: import shared projects.css chunk in RoutinesTab and VaultTab (`c5431f582`)
- **compat**: score canonical data dir on upgrade and invalidate portable cache on mesh_id convergence (`c96b28bd9`)
- **project**: serialize peer mirror git fetch and surface missing mount sync errors (`d575c3a90`)
- **cli**: bound scheduler and updater shutdown waits to prevent stuck draining state (`7feeffbb3`)
- **chat**: fix collapsible bubble body tap across iOS, macOS, Android, and Web (`cd1fc36e3`)

### Performance
- **buildtest**: skip unnecessary AST parses/comment stripping in guards and avoid python3 spawn in sleep_ms (`253cff45c`)
- **android**: keep streaming markdown fast path with safe angle brackets, cache tool chip labels, skip redundant timeline scans (`a7f02db92`)
- **apple**: add ASCII UTF-8 fast path for SyntaxHighlighter, zero-copy parseCSV, and inline flushPlain/memchr opts (`47a127f16`)
- **web**: lazy-load panel-settings, stage-shell, onboarding, and health-dock CSS chunks (`c9738e5e4`)
- **state**: add missing indexes for archived sessions, bot_tasks rowid order, session attachments, and cache obs covering scan (`a37e72b78`)
- **core**: replace compaction regex/ToLower and eliminate []rune allocs in hub & harness (`01f264cd6`)
- **android**: defer animation reads to layer/draw phase, cut SSE and markdown inline/table allocations (`db2bb1b7b`)
- **apple**: eliminate inline cache NSObject/tag-array allocs and guard list/space scans (`7058aa7d1`)
- **web**: lazy-load Projects CSS and MessageContextMenu, trim SSE/hydration churn (`aeead8ca0`)
- **storage**: zero-alloc memory filename checks, media JSON counter, and RFC3339 UTC fast path (`d99ceed56`)
- **core**: cut allocs in /api/status, compactBotStatusPreviews, probeLegacyStreamJSON, and HydrateTasksPlacement (`fc5add73a`)
- **channel**: cache /api/harnesses with singleflight and LRU-evict botMsgHTTPCache (`78bc7851a`)
- **android**: cut allocations in markdown inline/math/blocks, bubble collapse, and chunk batching (`c077f5ac8`)
- **apple**: add zero-allocation fast path to plainPreviewUncached (`102871d7d`)
- **web**: lazy-load conditional modals and chat/stage cards to trim entry bundle below 500 kB (`86752c361`)
- **state**: zero-alloc ASCII search/snippet/truncation and batch import update queries (`db56fd85f`)
- **hub**: replace compact tag regex with zero-alloc byte scanner and trim compaction summary allocs (`1298f54d8`)
- **hub**: short-circuit card URL scheme and regex checks on clean text (`50dd7b81b`)

### Maintenance
- **deps**: bump pebble-kit to ba51094 (`77845ef76`)
- **mesh**: remove duplicate race counters, bump pebble-kit, wire OnNetworkChanged, and annotate test sleeps (`dd8e331f0`)
- **channel**: clear mesh startup diag logs before seeding mesh-scope tests (`abb19a36e`)
- **sync**: sync DesktopHealthDock from pebble-kit c9dc1ff (`24123899c`)
- **deps**: bump pebble-kit to c9dc1ff (`448336aca`)
- remove stray worktree gitlink (`bea0167ae`)
- bump version to v0.3.100 (`60fa1eaa8`)
- **sync**: sync stage-chrome Android UI from pebble-kit f448d83 (`b11fefa3e`)
- **deps**: bump pebble-kit to f448d83 (`785ce3168`)
- **state**: reset bot_read_at between BenchmarkImportMessagesDetailedUpdates iterations (`6dbe9b8f3`)

## [v0.3.96] - 2026-12-26

### Features
- **compact**: wire structured goal, confirmedDecisions, activeErrors fields with tag-injection hardening (`2bd68a27a`)

### Bug Fixes
- **auth**: prevent unverified 401 kickouts, sync device tokens immediately, and demote direct mesh on 408 (`5640b2228`)
- **dream**: fix bot_tasks updated_at query, harden project dream resolution, add diag logs (`cbd1d13a3`)

### Performance
- **android**: reduce allocations in syntax highlighter & CSV parser, defer chevron rotation (`21b0771f4`)
- **apple**: bound SyntaxHighlighter cache key hash and drop CoW refs in SSE coalescing (`83492c40b`)
- **web**: lazy-load voice input bar and voiceAudio chunk from ChatComposer (`4553b251b`)
- **core**: replace ACP secret regex with byte scanner and type GET /api/settings DTO (`d2cdf0567`)
- **state**: add steady-state cursor fast paths and zero-alloc fixed UTC formatting (`d3fc40a2e`)
- **routines**: batch SQLite prefetch in /api/routines to eliminate N+1 queries (`2e42931fd`)

### Maintenance
- **testflight**: also attach latest valid build to internal beta groups (`7b67d7483`)
- **testflight**: trigger public sync via workflow_run after Release (`ddb312548`)
- **deps**: bump pebble-kit to 340d5e1 (`c1b1442d0`)

## [v0.3.94] - 2026-12-26

### Features
- **harness**: sync OpenAI >272K & Gemini 2.5 Pro >200K long-context billing rules, GPT-6 30m cache writes, and MiniMax-M4 (`0c13f5bea`)

### Bug Fixes
- **context**: drop legacy deferred archive notice and label compact rotation pills (`e75c87176`)
- **state**: track minimum (created_at, id) per turn key in loadContextStatsTurnRows (`82502176a`)
- **a11y**: preserve 48dp IconButton targets in Android VoiceRecordingHud, raise Apple vocab chip remove hit target, and guard voice/ package (`55098b4c7`)

### Performance
- **mobile**: optimize streaming markdown cache, chunk batching, and SSE refresh coalescing (`93174ccd4`)
- **web**: extract reducedMotion helper and guard redundant bot_status SSE updates (`3e1739de0`)
- **hub**: slab-allocate BotStatus slices, pool task count map, and batch pool env fingerprint keys (`0379ac8bc`)
- **channel**: cache bot-message ETags, avoid admin principal boxing, and trim bootstrap/sync-delta allocs (`4c6efc78f`)
- **state**: cache ListRipples with versioned invalidation and lazy prepared statements (`b38f72c3c`)
- **mobile-voice**: batch PCM16 buffer writes, avoid VoiceRecordingHud relayout/allocs, and direct-write Swift WAV encoder (`4e9f65174`)
- **web**: reuse cached reduced-motion query, guard jump pin reset, and bail out on missing wakeup bot (`f640c8b72`)
- **harness**: avoid stream decoder const-string allocs and noReply holdBuf alloc (`9b0c57f06`)
- **channel**: avoid header slice allocs on JSON/ETag/gzip paths and reuse WS frame buffers (`5c5ee96a7`)
- **state**: batch session metadata lookups, drop temp B-tree sort, and trim snippet/obs allocations (`214d8da56`)
- **mobile**: cache apple bot history reads, guard wakeup writes, drop duplicate connect_stage branch (`3c74eb83b`)
- **web**: cache reduced-motion query, tighten LiveTurn deps, and guard empty resync state (`491f75dc3`)
- **hub**: avoid sha256 concat/fmt copies, type context receipt JSON, RLock SyncConfigSnapshot (`372a72ffb`)
- **syncer**: fix io.CopyBuffer pool bypass and trim project hot-path overhead (`83929113b`)
- **memory**: lazy MMR pruning, zero-alloc ngram pair hash, single-pass secret scan (`5f91bb32d`)

### Documentation
- **prompt**: remove stale pre-expiry warm compaction, sync voice input, context receipts, and routine self-toggle (`57e65a201`)

### Maintenance
- **deps**: bump pebble-kit to 526c4be (`ee12c48a6`)
- **deps**: bump pebble-kit to 4659dc4 (`68d344020`)
- **ci**: stabilize desktop setup route test and webPerfR7 i18n benchmark (`3aadfe204`)

## [v0.3.86] - 2026-12-25

### Features
- **chat**: support click-to-toggle on collapsible assistant bubble body across Web, Apple, and Android (`d327c15f6`)
- **desktop**: upgrade pebble-kit to v0.11.0 and pass desktop trackpad pinch directly to remote host (`364463c58`)
- **hub**: record owner_kind=task context receipts for subagent turns (`0b91ea593`)

### Bug Fixes
- **mobile**: use heap-allocated os_unfair_lock_s pointer and atomic ActiveLocale snapshot (`7063dd0a4`)
- **desktop**: fix HUD FPS/bitrate/RTT telemetry, pause toggle semantics, and sync pebble-kit (`f98db3131`)
- **apple**: hard-clamp collapsed assistant bubble height with SwiftUI Layout (`bc8559c96`)
- **clients**: decouple client update banners by channel and fix Android fallback APK name (`bb5a3ac45`)
- **auth**: allow routine tasks to toggle same-bot routine enabled flag (`9762af198`)
- **android**: explicitly type memoized toggleExpanded lambda as () -> Unit (`a838af44f`)
- **hub**: fix wakeup startup recovery race and health CLI cfg.HTTP race (`435edf403`)
- **sync**: keep PortableApplyResult.Changed scoped to portable config on mesh_id convergence (`abd65098b`)
- **sync**: auto-converge legacy cluster mesh_id and sync hashed deviceTokens (`fccc570f8`)
- **android**: resolve Robolectric SDK jars via Gradle offline mode (`00ffe74d9`)
- **scheduler**: treat /healthz probe timeouts as unreachable, not handshake_mismatch (`ea8de9d9c`)
- **client-conn**: preserve mesh hints on 401/transient errors and durably persist learned fallbackHosts (`55c6080ec`)
- **desktop**: defer EnginePool SCStream prewarm until capture demand and mock non-capture tests (`19989a3ee`)
- **ui**: raise split sidebar min widths and fix narrow macOS Stage init (`369bc5e12`)
- **desktop**: add macOS single-instance guard, local service reuse, and Wails wake hardening (`deade725b`)
- **hub**: fix ScopeProject dream minNew gate and per-bot project cursor tracking (`495359b9e`)
- **hub**: preserve real session prefix_hash on warm turns and enrich context receipts (`d062ecacb`)
- **context**: sync session context tokens immediately across rotation, compact, remote live, and all clients (`a7a5c70a1`)

### Performance
- **mobile**: speed up 9-locale lookup and prevent collapsible bubble gesture restarts (`10ccc87cf`)
- **web**: fix lastBootstrapRef race and zero-alloc shouldCollapseBubbleText (`3812374bc`)
- **channel**: eliminate redundant JSON codec and map copies on live-sync hot path; fix 2 flaky tests (`151b99978`)
- **state**: add missing indexes, push bool checks to SQL, fast-path UTC parse (`4713f69c8`)
- **ci**: parallelize generated-sync checks, CI guards/scripts, and collage E2E (`b607caf94`)
- **mobile**: cache nonisolated sha256Hex, memoize row toggle lambda, skip empty wakeups filter (`801322692`)
- **web**: deduplicate bootstrap resync requests and short-circuit empty overlay plan (`507745717`)
- **eventlog**: index unresolved project_conflicts, reuse RawBytes in scans, use reader pool for fallback range queries (`65403a788`)
- **hub**: slab-allocate Status records and avoid fmt.Sprintf in live turn ID (`8383af0e4`)
- **ios**: optimize chat FPS and animation hitches across keyboard, sub-agents, markdown, and voice (`4d14c5a85`)

### Maintenance
- **cli**: reuse test binary for runner-daemon re-exec in subprocess test (`172fa694f`)
- **desktop**: align Android ping parity and Apple pong RTT tests with clientTs (`fc6aafafc`)
- **rpl_1798188747853_e37552d4**: land @audit-web - @audit-web (`9786ec03a`)
- **rpl_1798188747853_e37552d4**: land @audit-native - @audit-native (`b8e20a60d`)
- **rpl_1798188747853_e37552d4**: land @pebble-runtime - @pebble-runtime (`64098456a`)
- **rpl_1798188747853_e37552d4**: land @pebble-trans-cjk - @pebble-trans-cjk (`100aae6b2`)
- **rpl_1798188747853_e37552d4**: land @pebble-trans-eu - @pebble-trans-eu (`2177fe66f`)
- **scheduler**: close release channel before httptest.Server.Close to fix LIFO defer deadlock (`22dbf532a`)

## [v0.3.70] - 2026-12-25

### Features
- **voice**: support custom OpenAI-compatible ASR API across Hub, Web, Apple, and Android (`70c21ab94`)
- **settings**: split Voice Input into standalone settings tab across all platforms (`98f44b786`)
- **android**: add inline long-bubble collapse/expand and composer bottom clearance (`26c0ce01a`)
- **web**: add inline long-bubble collapse/expand and E2E test framework (`5eed3d501`)
- **backend**: sync _shared/USER.md into agy, tighten IM reply style, truncate long routine context (`10f2102a7`)
- **apple**: inline long-bubble collapse/expand and composer bottom clearance (`85a00c8c3`)

### Bug Fixes
- **android**: show voice polish mode options whenever polishEnabled is true (`aa8cd3c8c`)
- **update**: resolve symlinks for TargetPath check in TestInspectLocalArtifactReadOnlyValidation (`2dd1669be`)
- **scripts**: guard empty PASS_ARGS on macOS Bash 3.2 and pass purego tag in Linux pre-push tests (`accec1413`)
- **voice**: eliminate iOS SpeechAnalyzer crash, speed up voice startup, and add L4/L5 UI & E2E stress tests (`c5b94c693`)
- **apple**: replace clipping segmented pickers with native HubOptionGrid (`72daa3326`)
- **ios**: restore Scheme A pill taps and composer upload recovery (`7cf147e92`)
- **desktop**: persist and restore window geometry and selected bot across close/reopen (`e172ee644`)
- **e2e**: activate macOS Pebble.app for Stage Manager and read agent-desktop ref_id/bounds (`a45639ce5`)
- **cache**: persist rotate_decision on observations and exclude intentional skips from missed_cold_turns (`18ee41b1c`)
- **harness**: increase ACP cancel ack drain timeout to 1.5s (`d061e5a08`)
- **ci**: populate whatsNew and reuse open reviewSubmission in App Store submit (`61882b8fa`)

### Performance
- **android**: short-circuit complete mergeMessageUpdate and avoid 64K interimText copy (`d81cddf55`)
- **apple**: isolate ChatView header title views from live tool/interim transitions (`d1e32a52d`)
- **web**: memoize TaskStrip, avoid double queue filter, use charCode whitespace check, drop dead cachedStop (`ef36d71a3`)
- **state**: retain idle read-only SQLite connections up to maxOpen (`33fb1d85d`)
- **hub**: reuse live turn timer/buffers and cache enabledRoutines per lane (`7bc236f52`)
- **chat**: eliminate iOS keyboard dismiss scroll stutter and subagent card render jank across Apple, Android, and Web (`f420b8ccd`)
- **e2e**: speed up Web CDP and macOS Pebble.app bubble-fold E2E runners (`9c932a092`)
- **android**: empty fast path and cached overlay timestamps in groupTimelineOverlays, zero-substring formatToolSummary (`6a6b6cacd`)
- **apple**: eliminate timeline/msg CoW copies, short-circuit empty overlays, use cached bot lookup (`9783f9c35`)
- **web**: ignore line-comment apostrophes in streaming code fence risk check (`85dbc10ed`)
- **state**: add missing indexes for cold-start first user msg and context receipts, drop duplicate cache lookup (`024748245`)
- **hub**: add LocalAppendGen fast paths to eventlog cursor caches (`7b10d379e`)

### Maintenance
- **deps**: bump pebble-kit to 6c21d78 (`db22cea24`)
- **i18n**: replace defensive phrasing with positive wording across i18n, vault API, and site (`09feaf49e`)
- **ios**: add 12-scenario CADisplayLink FPS & hitch UITest suite (`853f35d97`)
- **chat**: overlay trailing expand/collapse text on fade mask across Apple, Android, and Web (`22b6633ca`)
- **web**: assert non-regression for term-batch micro-benchmark in webPerfR6 (`cf8cd249a`)
- **web**: relax dedupeAndNameFiles 600-dup speedup floor from 15x to 5x (`6e3dfc569`)
- **channel**: relax TestDesktopTaskHTTPAsyncRoute race-mode elapsed bound to 3s (`fdba22bbe`)

## [v0.3.66] - 2026-12-24

### Features
- **mobile-remote**: Scheme A top micro-pill, 3-finger tap & free-pan viewport (`1618cf986`)
- **voice**: add custom vocabulary dual-path injection and Voxt polish prompt (`d68131308`)
- **context**: upgrade Pebble context, rules, memory dream, compaction, and inspector architecture (`a66123fc2`)
- **voice**: add built-in voice input, dedicated voice polish agent, and cross-platform test framework (`bd3d86802`)

### Bug Fixes
- **ci**: include VoicePolishModels.swift for Apple tests using Models.swift (`e71008460`)
- **ci**: handle voice download cancel race and widen Go -race test headroom (`3b497d566`)
- **hub**: guard eventlog cursor caches with gen and hold trash cursor on active lane (`4c3b06e6c`)
- **hub**: skip active in-memory batches during pending task wake recovery (`4dcfd3d78`)
- **project**: invalidate local context cache when instruction or rule files change (`5cd55aae0`)

### Performance
- **macos**: tear down main window view tree and trim caches when closed to menu bar (`e4ecedf17`)
- **android**: atomic SyntaxHighlighter style cache, incremental streaming markdown splitter, and memoized dismiss callback (`059df9ca7`)
- **apple**: eliminate NO_REPLY CharacterSet allocs, CoW turnChunk batch copies, and fallback tail-hash gap (`fdf3e104c`)
- **web**: split LiveTurnCard & WinWindowControls, gate highlighter subs, coalesce viewport resize (`4cd79ffbc`)
- **storage**: index user exec-host lookup, slab-pack vec cache, tail-read durable leases (`36e7b6c6b`)

### Maintenance
- **deps**: bump pebble-kit to v0.10.0 (`dd1a327fa`)

## [v0.3.62] - 2026-12-24

### Features
- **streamlab**: add WAN chaos HTTP/SSE proxy and --network-profile support (`011e4b99`)
- **streamlab**: add Web and Android execution drivers and 4-platform report aggregation (`67230467`)
- **streamlab**: integrate live macOS and iOS Simulator dual-pass execution (`a0cd6eef`)
- **mesh**: wire pebble-kit v0.8.0 pairing circuit breaker and QUIC reverse verification (`16a471ed`)
- **e2e**: add Pebble StreamLab cross-platform streaming test framework (`9715a744`)
- **settings**: unify notification categories under App General Notifications across Web, Apple, and Android (`a6268d50`)

### Bug Fixes
- **chat**: settle chat thread on keyboard dismiss across iOS, Android, and Web + add iOS XCUITest suite (`cb6cd255`)
- **streamlab**: filter >10s sentinel framestats in android_gfxinfo (`0f7008fc`)
- **streamlab**: wire Android DEBUG auto-connect intent and fail strict gate on frames=0 (`2f5118da`)
- **streamlab**: drain ChaosProxy SSE stream before teardown on WAN profiles (`bc9980f3`)
- **streamlab**: support internal/web/dist and live Playwright auth/onboarding flow (`254cc376`)
- **streamlab**: wait for iOS cold-launch warmup and ignore silent NO_REPLY in blankAfterLive probe (`ef389cbf`)
- **streamlab**: honor --macos-app in preflight and activate macOS window before Pass 1 (`d37636c3`)
- **hub**: preserve immediate setLiveText for mid-flight GetTask hydration (`6239a1a5`)
- **ci**: sync pebble-kit apple mesh mirrors and fix android unit test params (`a56fb6da`)
- **chat**: anchor live cards chronologically and hide non-user subtask replies from queued tray (`bd86743e`)
- **auth**: block sub-bot tokens from parent session, bootstrap, routine, and update mutations (`1eb1f357`)
- **ui**: prevent banner pill buttons from wrapping on narrow screens across Apple, Android, and Web (`51b781ca`)
- **test**: complete host env, gitconfig, benchmark, and web test isolation (`17cdf5c9`)
- **native**: collapse vault and settings headers on compact scroll (`c22865fc`)
- **live-turn**: hold back streaming NO_REPLY and hide empty prose bubbles across all clients (`6c5f5927`)
- **apple**: consolidate macOS streaming TextKit/layout fixes and sync non-streaming prose across Apple and Android (`d5f5d025`)
- **live-activity**: sync lock-screen tool updates across backend, Apple, and Android (`fdf931c8`)

### Performance
- **desktop**: upgrade pebble-kit v0.9.0 and destroy idle WebView windows in tray (`d1947ac8`)
- **memory**: trim idle background memory across server, desktop, web, Apple, and Android (`4f017dd2`)
- **stream**: round 2 tc-07 prose monotonicity, tc-08 history isolation, and go sse low-alloc (`117158a9`)
- **stream**: round 1 hot-path optimizations across hub, web, apple, and android (`43faf608`)
- **android**: structured SyntaxHighlighter cache keys, palette ref fast path, and backward recentToolsForTurn scan (`c6426c1b`)
- **apple**: fast LUT hex encoding, single-pass LiveActivity sync, and O(1) bot lookups (`083d5a1f`)
- **web**: lazy-load syntaxHighlight and ChatErrorCard, stabilize GeneralTab push toggle callback (`854313c0`)
- **state**: slab-allocate cloneBotTasks and optimize GetLatestBotTaskEventsByType (`b04494e2`)
- **hub**: add incremental eventlog cursor caches and deduplicate bot host view reads (`ee55f1c6`)

### Documentation
- **prompt**: sync slim MCP default, computer_use vault allowlist, sub-bot boundaries, and bot update approval card (`5de15bda`)

### Maintenance
- bump version to 0.3.58 (build 451) (`04cd82a0`)
- bump version to 0.3.57 (build 450) (`0cd54ea3`)
- bump version to 0.3.56 (build 449) (`c6fa7c45`)
- **apple**: sync LANDiscoveryBrowser.swift from pebble-kit (`bcd727b3`)
- **auth**: use cross-bot memory index write for sub-task coordinator self-approval test (`83055ffb`)

## [v0.3.47] - 2026-12-24

### Features
- **sub-bot**: add real-time Context Ring across backend, Apple, Web, and Android (`af093aca`)
- **update**: route bot update apply through approval card and fix Stage terminal token leakage (`ae769af1`)
- **coordinator**: enforce non-blocking sub-bot dispatch and expose task_spawn in core/slim MCP (`4ead144a`)
- **context**: sync 200K default context window across Web, Apple, and Android (`53d2fe6d`)
- **vault**: add personal_info kind with customizable fields across backend, MCP, Web, Apple, and Android (`d407b957`)
- **vault**: auto-trigger biometric unlock on Vault entry for Apple and Android (`a44fe7fd`)
- **context**: default compact_context to after_turn, promote to slim MCP tools, and lower default window to 200K (`293241c9`)

### Bug Fixes
- **context**: backfill actual first-turn tokens for checkpoint and pebble_compact rotations (`6c7e9269`)
- **test**: scrub inherited PEBBLE_* host env in TestMain across packages (`c706d75f`)
- **apple**: eliminate macOS 26+ floating composer rectangular blur pocket and empty safeAreaBar leak (`17913360`)
- **apple**: use scrollable HubMultilineTextEditor for long-text form fields (`e29c88eb`)
- **pebbleapi**: align computer_use vault capabilities with MCP allowlist (`51eccc50`)
- **native**: snapshot pre-fetch message IDs before bootstrap to prevent dropping in-flight SSE messages (`dce8a0db`)
- **desktop**: sync Wails status/startup, harden desktop build verify, and polish upload auth/errors (`e5ce798f`)
- **update**: detect Pebble Desktop targets and embed fast-verify version stamp (`33eacd3f`)
- **vault**: expose vault tools to computer_use and pin checkout nodeId (`84affac7`)
- **mcp**: keep core tool schema within 25000-byte ceiling after adding personal_info preset (`baaa21ea`)
- **auth**: allow computer_use workers bound to remote mesh host targets (`3d8eef38`)
- **hub**: avoid leaking internal coordinator wake prompts in hop-limit fallback receipts (`b4ffec8d`)
- **hub**: promote final plain-text reply after mid-turn send_message work and align IM brevity prompt (`433dcaf3`)
- **attachments**: harden upload resilience across server, tunnel, web, apple, and android (`6bf9a529`)
- **secrets**: prefill known non-sensitive fields and Vault usernames on secret cards (`f72cdb6e`)
- **live-activity**: prevent Dynamic Island expanded bottom clipping (`d817442f`)
- **live-activity**: serialize APNs subBots fields and soften headline weight (`b1704b0f`)
- **cards**: eliminate unexpected interactive card timeouts across all layers (`0a44d544`)

### Performance
- **android**: lock-free isoInstantCache, zero-regex compactToolLabel, and cut SSE JSON/Set allocations (`528d76c1`)
- **apple**: zero-alloc SyntaxHighlighter keywords, avoid duplicate buildRaceCandidates, and O(1) DesktopView bot lookup (`d9695557`)
- **web**: lazy-load CreateBotModal, ChatSettingsPopover, and conditional chat cards (`4423b04d`)
- **storage**: optimize embedding scans/cosine similarity, RawBytes reconcile, and embedding indexes (`47fe414d`)
- **hub**: eliminate redundant live prose builders, batch placement hydration, and cache per-call steer/SC lookups (`3b191ef3`)

### Maintenance
- **channel**: use RFC 3849 IPv6 documentation address in TestShouldUpgradePeerToDirectLANAsync (`c8ed070c`)
- **sync**: sync stage chrome Apple mirrors from pebble-kit (`761a601c`)
- **git**: remove accidental untracked worktree gitlink (`510f5cdc`)
- **update**: compare Windows app binary paths via samePathOrFile on case-insensitive FS (`77a855c3`)
- **deps**: bump pebble-kit to 155d00b (v0.7.2) (`c8af0c8a`)
- **merge**: tighten PEBBLE.md within 1600-byte slim budget after merging origin/main (`c3bb5404`)

## [v0.3.40] - 2026-12-24

### Features
- **ios**: route in-app client updates directly to App Store (`3d3450ad`)
- **update**: add Mesh artifact relay, Windows self-update, and event-push offers (`e7a7a742`)
- **mobile**: wire Android Mesh APK self-updater and iOS client update UX (`e1d1d320`)
- **preview**: add syntax highlighting, HTML sandbox preview, and rich file viewers across Go, Web, Apple, and Android (`209c9d74`)

### Bug Fixes
- **ios**: include cached Bonjour LAN mesh links in buildRaceCandidates (`bdb5cc5f`)
- **apple**: hide duplicate Section+Picker labels and add i18n/bundle/picker guardrails (`b4a98e49`)
- **web**: avoid invoking onPeersChange inside setStatus updater (`bcad09b0`)
- **mesh**: use isCellularOnly for iOS tunnel race and prevent stale online peers on Android/Web (`779d6cbf`)
- **mesh**: add /api/mesh/punch endpoint and pass onCellular on iOS (`a5d7e19d`)
- **hub**: guard single-bot portable meta cache against stale concurrent rollback (`31cbc2e2`)
- **browser**: use ephemeral CDP port 0 and discover bound IPv4/IPv6 endpoint (`a29c5e09`)
- **tunnel**: auto-match DERP region with hysteresis, reuse warm tailcat client, aggregate race errors (`f2199d86`)
- **mobile**: raise resume race timeouts and add 24h TTL with failure pruning for mesh hints (`a87ef359`)
- **tunnel**: reset stale hints and retry silently on tailcat UDP timeout (`b4b2cd9e`)
- **ci**: compare ICO pixels in win-syso check and align Apple rotation order test (`f7704437`)
- **desktop**: sync pebble-kit ffmpeg_missing/health-dock fixes and localize DesktopHealthDock (`691610ad`)
- **hub**: parity audit fixes for eventlog, dream dedup, dividers, tools, tokens, and utf-8 recovery (`00f9ad27`)
- **state**: parity module A sync, dedup, cold-start, and tool normalization (`1cf9caec`)
- **parity**: pure-stdlib syso sync and three-client message/rotation parity (#1, #5, #6, #12, #18, #19) (`efc76161`)
- **android**: replace deprecated createTempDir in ApkSelfUpdaterTest (`c94ee811`)
- **update**: align Windows install target and relay LRU tests with Windows self-update (`e19c9273`)
- **update**: wire __apply-windows CLI helper and guard nil Sync config (`d615660d`)
- **sync**: cap ACP tool titles, sync cards/reassignments/rotations, and order dividers (`0cf77a31`)
- **context**: compact seed tools, dedupe agent_reply, sync rotation backfill, align CJK estimate (`d4f222a6`)

### Performance
- **android**: add block highlight cache, O(n) agent_reply scan, and cut hot-path allocations (`6f57d4ba`)
- **apple**: fast-path CJK streaming splits, plain styled inline spans, and UTF-8 preview scan (`7c4fd19e`)
- **web**: decouple desktopV2WireCore from entry and lazy-load SettingsView tabs + SecretRequestCard (`cdcedd99`)
- **storage**: reuse RawBytes in eventlog row scans and index context_rotation backfill (`3e82632d`)
- **hub**: cache pending wakeups in botStatusStats and parallelize WarmModelsCache detection (`f92aae6c`)
- **update**: round 3 stability, concurrency & range-resume hardening (`a0fcf1b4`)
- **update**: accelerate mesh auto-update relay cache, SHA256SUMS, and Android APK staging (`b9af1a86`)
- **preview**: optimize syntax highlighters, virtualized large-file readers, and bounded Go reads (`5436fbb7`)
- **android**: isolate store.bots reads and eliminate hot-path list/map allocations (`061ce957`)
- **apple**: eliminate redundant observable writes, 60Hz prose layout animations, and v2 pong JSON parsing (`2e12ba10`)
- **web**: split i18n, desktopTarget, StageShell, overlays, and chat modals out of entry bundle (`9a4d1598`)
- **storage**: prepare batch SQL statements and add targeted query indexes (`5f696053`)
- **hub**: eliminate O(N^2) remote live chunk appends and double bot_status unmarshal (`61d6d480`)
- **web**: keep open-fence streaming syntax highlight O(delta) (`4fef304e`)
- **context**: slim default MCP toolset/guide, filter ws noise, fix cold-reset divider & est (`7b15cc2c`)
- **web**: sink liveTurnMap into external per-bot liveTurnStore (`53017223`)
- **state**: add bot exec host & outbox indexes and remove getLazyStmt double lookups (`98bd1820`)

### Refactoring
- **mesh**: adopt pebble-kit ba10e71 shared Go and Apple net helpers (`3bcccb96`)
- **ios**: adopt Candidate A pure 2-tier Live Activity layout (`1ddce868`)
- **hub**: reuse harness.NormalizeToolDisplayName and drop no-op divider re-update (`1b4088f4`)
- **live-activity**: adopt 3-zone tonal layout, tinted-outline sub-bots, and semantic tool chips (`69664b44`)

### Maintenance
- **sync**: sync PebbleConnectProgressView and WinWindowControlsCore from pebble-kit (`585c89ff`)
- **deps**: sync pebble-kit 87ba41b (Apple generated mesh files and Go pin) (`ca3de8ee`)
- **deps**: sync pebble-kit ba10e71 (Apple generated mesh files and Go pin) (`6d4bff21`)
- **deps**: bump pebble-kit to 4dac6c8 (Linux IPv6 flags, physical egress OOB, IPv6 direct upgrade) (`579b3717`)
- **deps**: bump pebble-kit to e068798 and sync Apple racer + Android benchmark test (`0275f525`)
- **update**: annotate intentional singleflight timing sleep for archcheck (`02bd6a34`)
- **sync**: sync generated pebble-kit mirrors to fc30b03 (`8ba4fee5`)

## [v0.3.32] - 2026-12-24

### Features
- **stage**: add fullscreen preview toggle for document and file tabs across Apple, Android, and Web (`6c3779af`)
- **settings**: add config snapshots timeline, diff preview, and rollback UI across Web, Apple, and Android (`2d91e97e`)
- **config**: add sanitized Git config snapshot history and rollback (`9fef84f7`)

### Bug Fixes
- **harness**: run initial auth probe in goroutine in stale-inflight regression test (`477bbb43`)
- **harness**: guard authCache against stale pre-invalidation inflight writes (`838da960`)
- **a11y**: raise Android clickable min-heights to 48dp, sync PebbleHealthDock targets, and guard heightIn (`29821216`)
- **state**: enforce closeMu -> stmtMu lock order in getLazyStmt to prevent AB-BA deadlock with Close (`597c28a5`)
- **sync**: prevent passive bootstrap overwrite and preflight routine harness readiness (`bdd3827c`)
- **cache**: scope empirical cold-start base and align missed-cold floor (`38e7b8d7`)
- **apple**: await MainActor ClientDiagnosticsLogger calls inside iOS race closure (`8af2b542`)
- **conn**: surface rejecting host on race 401 and log offline events locally (`7191a28c`)
- **tunnel**: respect active demotion cooldown when stale direct mesh probe finishes (`502c9040`)
- **opencode**: drop unsupported todo event types and fall back unfiltered on 400 (`7171a33f`)
- **settings**: clarify host-only update scope and compare against host version (`f2f5e902`)
- **test**: disable /api/health cache TTL in TestHealthCLIWorkspaceScopedTokenEndToEnd (`7a765a72`)

### Performance
- **android**: isolate liveTurns reads via derivedStateOf and defer trim in isLiveTurnAlreadyPersisted (`2403f6c4`)
- **apple**: cache read user message IDs and replace string memo keys with structs (`f75e29ad`)
- **web**: stabilize sidebar liveTurn props, lazy-render collapsed agent_reply, and trim R21 baseline burst (`21a4c324`)
- **state**: fuse GetContextStats SQL scans and reuse cached cache_window_profiles snapshot (`e0936c04`)
- **hub**: coalesce harness probes, memoize ListSessions lookups, and stat-cache workspace instructions digest (`6af02aee`)
- **markdown**: eliminate O(N^2) rescans on unclosed brackets, footnotes, HTML tags, and details blocks (`8e045ae5`)
- **web**: memoize ChatHeader, avoid per-chunk readUserMsgIds/syncSeamlessFinalId churn, and eliminate trim alloc in liveTurnHasOutput (`397125b1`)
- **native**: coalesce Apple SSE chunk dispatch into single MainActor hop, reuse cache hashes, and avoid Android SSE seq String re-parse / regex recompile (`38f90c59`)
- **web**: lazy-load SettingsView, BotInfoView, rare modals, and secondary stage panes; rebalance test shard weights (`60d47169`)
- **hub**: eliminate O(k^2) task stream coalescing, O(t^2) tool formatting, and redundant liveText/liveTools copies (`f01b1f24`)
- **state**: lazily prepare 89 internal SQLite statements on first use (`c9bc90fe`)
- **harness**: speed up -race tests via shell sem sizing, RGBA/YCbCr resize fast paths, and deterministic channel sync (`8823573b`)
- **android**: add Jetpack Baseline Profile (profileinstaller) and lazy SharedHttp OkHttp clients (`84c3e6de`)
- **mobile**: defer non-critical cold-launch work (diagnostics, media prewarm, mDNS, keystore) and prioritize SSE/active chat (`dc48e598`)
- **mobile**: prioritize active chat delta fetch on resume, start SSE immediately, and tighten retry/reconnect backoff for <=1s SLA (`9baca7b1`)
- **mobile**: race LAN peers concurrently, prioritize RFC1918 over CGNAT, and coalesce resume (`1a5a2128`)
- **harness**: pre-expand redact secrets per process/turn and cut expansion allocs in half (`74cd0982`)
- **android**: add bounded mtime-validated read cache and 64KB IO buffer in ChatHistoryCache (`eb23f7f8`)
- **ios**: guard and coalesce redundant requestScrollToBottom triggers (`c0ae26f3`)
- **sync**: raise liveSyncMaxQueuedEvents to 512 and coalesce message notifyLocalSyncChange calls (`d988511a`)

### Documentation
- **prompt**: sync config snapshots/rollback CLI, federated MCP dedup, and host-only update scope (`d084b164`)

### Maintenance
- **release**: switch auto-release to direct-to-main without PR churn (`7856830d`)
- **diaglog**: sync Apple session-prev reload from pebble-kit (`05ae63fd`)

## [v0.3.28] - 2026-12-23

### Features
- **chat**: add target host selector to code block Run button (`24a8d557`)
- **harness**: add Claude Opus 5.6, Sonnet 5.6, and GPT-6 Astra model pricing (`0932afd6`)
- **settings**: add push category toggles and quota burn-rate/daily cap UI across web, apple, android (`b7d6893a`)
- **push**: add category toggles, quota burn-rate & daily cap, and system alerts (`dd2208cf`)
- **quota**: add V1 per-account quota alert and reset notifications (`97efb86f`)
- **push**: notify on project repo sync divergence with fingerprint dedup (`88431b7c`)
- **prompt**: use positive routing guidance in PEBBLE.md and MCP tool descriptions (`333cf5b5`)
- **compat**: cross-version pairing, sync R/W split, desktophost join sync feedback & matrix tests (`ba8af218`)
- **update**: add signed manifest verification, anti-downgrade, rollback guard, idle AutoApply, and client updates (`dfd390eb`)

### Bug Fixes
- **hub**: filter noisy divergence alerts and stabilize 24h dedup fingerprint (`992eb3e1`)
- **apple**: move mark read/unread swipe action to trailing edge (`dd762c66`)
- **ci**: update DesktopV2ConformanceTests to 15 error codes and serialize QuotaAlertsCard bodies as maps (`55415926`)
- **cachewindow**: unify log-scale midpoints, confidence, and CJK cold-reset seed tokens (`be81634b`)
- **ui**: native remote desktop controls across Apple/Android/Web and flatten macOS menu bar (`8c121d82`)
- **cachewindow**: align HitProbability sigmoid scale with log-time fitLogisticMidpoint (`3882a4b3`)
- **ios**: eliminate keyboard animation lag and redundant scroll/focus ticks (`d51a9569`)
- **chat**: sync bot_read_at and infer Read on active output/replies across Apple, Web, and Android (`d621df2d`)
- **windows**: reduce firewall popups with fixed regress bin, RT_VERSION syso, install scripts, and default port 4433 (`fbb8fccb`)
- **windows**: forward PEBBLE_WEBVIEW2_* options into Wails v3 and harden parallels_regress (`9336c46a`)
- **mcp**: deduplicate host MCP servers by normalized upstream target across harnesses and nodes (`882a7957`)
- **sync**: include connected trusted same-mesh peers in liveSyncPeerHosts (`d3b6f86e`)
- **desktop**: fix menu clipping, agy icon, auto-run badge, and Windows IME focus (`a3da23aa`)
- **desktop**: gate ws_h264/ws_hevc caps on local ffmpeg availability off macOS (`11d7c5a9`)
- **windows**: hide subprocess consoles via pebble-kit/procutil and fix maximize/restore icon overlap (`702db725`)
- **apple**: serialize quota alerts and push categories DTOs as JSON dict for callAPI (`bc674d36`)
- **a11y**: raise macOS platformControlSize to .regular, fix small hit targets, and add nativecheck guard (`a1100706`)
- **settings**: smooth Message Detail slider drag and single detent haptic on iOS/Android (`09bfe260`)
- **hub**: inherit default harness and model when creating bots without overrides (`c0b4344c`)
- **cache**: enforce log-space TTL monotonicity, exclude manual resets from compaction, detect workspace instruction edits (`dd700036`)

### Performance
- **android**: add lightweight Trace section helpers for mobile sync benchmarks (`b7dbe4d6`)
- **ios**: add OSSignpost helpers and scrollToBottom signpost for sync benchmarks (`aea52a0f`)
- **sync**: add dropped_chunks counter, F1-F4/S0-S5 benchmarks, P2 gates, and fix S0 750ms split (`36f8885d`)
- **desktop**: reuse hub.Status snapshot and cache local desktop Status with singleflight (`7b994a67`)
- **health**: cache /api/health with singleflight, reuse peer snapshot, cache browser probes, and batch task query (`956c60e2`)

### Refactoring
- **mcp**: rename NewAggregatorPolicy to NewStrictDenyAggregatorPolicy and clarify policy semantics (`90df7d7b`)

### Documentation
- **site**: point Pebble Bot Hub iOS download link to live App Store (`cbd17bbc`)
- **site**: sync version to 0.3.28 and update shipped capabilities (`994d525b`)
- **prompt**: sync /new, federated host MCP, signed auto-update, and quota/push settings (`3bea8128`)
- **site**: polish device downloads, drop Pro labels & footer docs, add Pebble Desktop hero section (`bf92aa8d`)
- **site**: tighten hero and section copy across EN and ZH (`0985a435`)
- **site**: apply V6 copy (private mesh, persistent bots, agent orchestration) (`ae625683`)

### Maintenance
- **release**: fix build inversion to 421 and add weekly App Store auto-submit (`f80fce5d`)
- **appstore**: default releaseType to AFTER_APPROVAL in upload_asc.py (`537037fb`)
- **e2e**: require non-Tailscale control path alongside Tailscale runs (`54da38c9`)
- **update**: skip binary downgrade StartApply assertion on Windows (`464bbd2f`)
- **deps**: bump pebble-kit to 31e5821 and sync ffmpeg_missing i18n/protocol across Web, Apple, Android (`d9cc2137`)
- **windows**: unify win-caption CSS classes, enforce repo-wide HideWindow AST guard, and add WebView2 CDP/SSE probe (`5f1929b9`)
- **sync**: sync tooling from pebble-kit (`8e5a3631`)
- **update**: sync update-manifest.py from pebble-kit (`ad10b912`)
- **ci**: close idle conn before upgraded GET and widen settings sync bench wait (`93970518`)
- **license**: adopt MIT-NC + No Claude license and block Claude crawlers (`9d36dfc4`)
- **i18ncheck**: guard InfoPlist.strings usage description and placeholder parity (`bcbe65e9`)

## [v0.3.24] - 2026-12-22

### Features
- **mcp**: wire V2 cross-node mcp.catalog/mcp.call and multi-platform Settings UI (`0c78862f`)
- **desktop**: single-layer floating Pebble pill and 4-row control panel (`455648b4`)
- **memory**: add portable Memory Import V1 across Go, Web, Apple, and Android (`68bda688`)
- **mcp**: aggregate 5 host MCP sources with default-allow, provenance, federation & approval unpacking (`420441d3`)
- **showcase**: publish bilingual App Store screenshots and 4-tab site gallery (`7842538c`)
- **live-activity**: switch running indicator to 0Hz SF Symbol tool state (`81aeacc1`)

### Bug Fixes
- **apple**: use Palette.s2 instead of nonexistent surface2 in SettingsMCPServersSection (`3a34e2f0`)
- **mcp**: fix Android/Apple theme tokens and raise remote mcp.catalog timeout to 15s (`c048e5da`)
- **apple**: add PrivacyInfo.xcprivacy, NSFaceIDUsageDescription, and tighten ASC review notes (`eff27f47`)
- **project**: drain flush-only receive-pack bodies before spawning git to enforce 413 on gzip bombs (`d9f9e509`)
- **harness**: redact encoded secret variants and unblock SSEListener stop in XTC-09 (`ba18a94d`)
- **hub**: suppress leaked internal control tag fragments from routine receipts (`4788c06a`)
- **hub**: set GIT_OPTIONAL_LOCKS=0 in cleanGitEnv to avoid index.lock race with concurrent agent git commands (`e76385e9`)
- **desktop**: fix telemetry & v1 decodeMs, wire mode reset, drop 4 dead routes (`250e5b34`)
- **cache**: hydrate chat history synchronously on cold open and flush on background (`77d91bfa`)
- **macos**: avoid NSWindow.m:1086 fullscreen exit freeze and safely exit fullscreen on dismiss (`d10b3c52`)
- **desktop**: purge legacy auto-bundled bot-host so macOS native CGEvent drag runs and omit hover buttonsSet (`0c9fe544`)
- **tunnel**: demote degraded wan_p2p direct mesh on consecutive timeouts with backoff cooldown and recovery probe (`d9ac8f73`)
- **web**: prevent streamDrip rAF churn/hidden-tab stall and isolate 8-case roundtrip E2E (`69ac766f`)

### Performance
- **archcheck**: short-circuit media engine scan with literal bytes prefilter (`4be6a9ab`)
- **mcp**: fast-fail remote catalog probe and negative-cache errors (`f68159d2`)
- **api**: slim projects list mirror, add ETag/prewarm for MCP & models, reuse local catalog server (`a23501ec`)
- **mcp**: add TTL+SWR+singleflight catalog cache and summaryOnly RPC mode (`aedfbda8`)
- **desktop**: pool mesh stream buffers, fast-path Apple pointer, offload Android StillJPEG, sync web SDK (`267875ad`)
- **native/desktop**: sync optimized PebbleStageChromeLayout for iOS, macOS, and Android (`2d0c1ee1`)
- **web/desktop**: sync throttled DesktopHealthDock with rAF gaze and timer cleanup (`ccfc5796`)
- **desktop**: avoid blocking wan-direct connect on LAN upgrade and shorten stale handshake timeout (`894f4132`)
- **sync**: add exponential failure backoff to runAutoSyncLoop to stop hammering degraded peers (`6b1dc2fd`)
- **eventlog**: run independent reconcile, git snapshot, and maintenance tests in parallel (`7b61f972`)
- **web**: optimize live timeline prefix reuse, bound markdown cache, and add chat stress E2E/benchmarks (`d557e5d3`)
- **apple**: add chat stress benchmark and optimize streaming hot paths (`3f2db1f4`)
- **hub**: pre-size live turn buffers and add multi-turn SSE/cross-host stress suite (`654dd9ea`)
- **android**: stress-test and optimize multi-turn chat streaming hot paths (`a4b1a820`)

### Documentation
- **rules**: require full-segment end-to-end speedtest and perf patrol coverage (`b549549a`)

### Maintenance
- **parity**: align dual-app capabilities, add checkkit gates and pebble-kit lag check (`c2301d25`)
- generate Signing.local.xcconfig in Xcode Cloud post-clone hook (`33fdd8da`)
- support PEBBLE_KIT_TOKEN in Xcode Cloud iOS tunnel pre-build hook (`a740d2cd`)
- add Xcode Cloud iOS tunnel pre-build hook and remove duplicate GHA TestFlight upload (`c62e074a`)
- **channel**: annotate bounded refresh_stream poll for TestAsyncTestSleepDiscipline (`ff3c9c70`)
- **appstore**: sync targetVersionString to 0.3.24 (`c33613e8`)
- **appstore**: update copyright metadata to 2026 Pebble (`b85a8c9c`)
- **archcheck**: annotate bounded poll sleep in desktop_v2_advanced_test (`f18b47d8`)
- **ci**: stabilize Windows HTTPServer startup poll and async refresh_stream assertion (`cfce3eba`)
- **deps**: bump pebble-kit to v0.6.1-0.20261222055443-9bffab8f0cb0 (`2575b8e1`)
- **release**: trigger Auto Release immediately on version.json push to main (`4aabfe2e`)
- **release**: run Auto Release check every 6h (10 */6 * * * UTC) (`7ec5fd18`)
- **release**: switch Auto Release from per-push to daily schedule (10 20 * * * UTC) (`09ebfcf9`)
- **eventlog**: ensure high-byte eMidLow in HLC tie test to eliminate random hash inversion flake (`a6cb3eb7`)
- **web**: use median trials for dedupeAndNameFiles benchmark in webPerfR21 (`f5dd88bc`)
- **web**: relax brittle >=100x CI wall-clock speedup floors in webPerfR21 to >=20x (`f6e8f9b3`)

## [v0.3.21] - 2026-12-21

### Features
- **apple**: add multi-turn chat round-trip test suite and guard stale turn_chunk (`a67e8ca3`)
- **android**: add multi-turn chat round-trip test suite and fix emoji drip & stale turn_chunk (`9cf94dbe`)
- **e2e**: add 104-scenario chat interaction matrix and cross-device cold/warm lifecycle suite (`61812e56`)
- **e2e**: add web multi-turn chat round-trip E2E suite and fix stream burst & composer resize lag (`3fdd2da7`)
- **takeover**: add cancel/dismiss action to sticky banner across backend, Apple, Web, and Android (`33315398`)
- **live-activity**: add 1fps 3-state trail dots and live sub-bot status (`7321afd6`)
- **chat**: render image attachments as standalone cards outside text bubbles across Apple, Web, and Android (`c307dbbc`)
- **settings**: refactor settings IA to 4-domain 12-tab 4-layer hierarchy across Go, Web, Apple, and Android (`3d6401d0`)
- **stage-chrome**: sync pebble-kit 4cb5d8a stage chrome layout (`77927c01`)

### Bug Fixes
- **web**: eliminate commit-frame 96px placeholder bounce, cross-device scroll yank, and sandbox daemon leak (`fa55859c`)
- **cache**: preserve reattach turn start, new_session miss attribution, and resumed turn-1 cold reason (`9dcbdb18`)
- **chat**: add web stale turn_chunk guard, sync scroll-up lock, and Makefile roundtrip targets (`653cc64f`)
- **chat**: pair latest thought with active tool burst and preserve shell command head in chip labels (`bfe1f53d`)
- **context**: show pending placeholder and backfill manual rotation divider after first turn (`ae96431e`)
- **harness**: preserve safe native search settings and allow read-only web search tools (`96c25de9`)
- **apple**: isolate InterimShimmerFooter and LiveProseTailDot opacity pulse from layout geometry (`03267c63`)
- **stream**: split live turn segments at outbound assistant and task stage boundaries (`70960f8e`)
- **vault**: make PebbleVaultAccessGate @Observable and prevent biometric prompt auto-relock (`fdd6c26c`)
- **secret**: default username/email/text fields to plaintext across hub and clients (`26660493`)
- **ui**: fix dark-mode swipeActions white-on-white delete, add Mark Read parity, and harden contrast guards (`cc3d0bba`)
- **harness**: retry ETXTBSY and skip caching exec errors in Claude --autocompact probe (`af93047f`)
- **browser**: bound Page.captureScreenshot with 30s default timeout (`c94ad80f`)
- **chat**: compact tool chip paths and keep collapsed tool row single-line across Web, Apple, and Android (`c90d5a3e`)
- **scripts**: retry sandbox directory removal on APFS async flush (`57fee022`)
- **browser**: fall back to url.Parse on IPv6 brackets and non-digit ports in isCleanHTTPURL (`4648974e`)
- **harness**: strip trailing CR/LF in R21 secret redaction pre-scan to match RedactWriter (`ae36ca3c`)
- **memory**: avoid caching partial dismissedSet on row scan errors (`9711db01`)

### Performance
- **deps**: bump pebble-kit to 6794213 for R21 100x mesh, mediaqueue, vault, and autofill fastpaths (`5f3d7531`)
- **browser**: R21 round-2 zero-alloc CDP event prefilter and BotUpdate field summary (`6dcf550b`)
- **channel**: R21 hot-path optimizations across channel, browser, config, execplane, pebbleapi (`af42df0e`)
- **web**: R21 round-2 memoization across timeline, tasks, vault & routine search (>=100x) (`227d054f`)
- **state**: R21 100x hot-path optimizations across state, memory, eventlog, and durable (`74f85566`)
- **hub-harness-mcp**: R21 100x hot-path optimizations (`ba07f9dd`)
- **web**: R21 100x client runtime hot-path optimizations (`383c1fce`)

### Maintenance
- **harness**: eliminate turn/start cancel race and bound turn 2 in TestCodexWarmProcKeptAliveOnCleanInterrupt (`d27ae263`)
- **channel**: query excludeChunks before full events to eliminate post-completion append race (`a42502d3`)
- **ci**: wire remaining 5 Swift contract tests and PebbleMacTests into verify-apple (`16e08cee`)
- **ci**: wire Apple Swift contract tests into verify-apple and add link-pebble host-daemon contract test (`a155892c`)

## [v0.3.16] - 2026-12-21

### Features
- **chat**: add /new slash command and unify manual rotate context_rotation divider (`6e06f56c`)
- **ui-mode**: split Chat timeline detail slider and Settings exposure toggle across Go, Web, Apple & Android (`35d3b950`)
- **context**: add Rotate context action alongside Compact context across Web, Apple, and Android (`1745b80d`)
- **swarm**: integrate LAN routing, skill index, vault default lock, subagent defaults, and desktop IP helper delegation (`af85d75b`)
- **mesh**: persist and propagate immutable genesis meshId (`a17fb6ce`)
- **mcp**: add Option C local MCP tool aggregator gateway and harness isolation fixes (`02b37af1`)
- **ui-mode**: add Focus/Developer mode across Web, Apple, Android & Unbox (`cd7ece43`)
- **ui-mode**: wire Go settings API, Web Focus/Developer presets, 7 categories, and canonical i18n (`4b5901cf`)
- **config**: add UIModeConfig with 7 categories, per-node overrides, and legacy auto-reveal (`5c404214`)

### Bug Fixes
- **health**: skip local watch probe checks on non-leader, remote-pinned, or vetoed nodes (`cd1f9562`)
- **native**: sync stage-chrome 79c3fdf/305d744, guard BackHandler overlays, and align prominent foreground (`38d9d49d`)
- **desktop**: fix stationary press-and-hold hover clobber, flat V2 HID routing, macOS repeat, and touch long-press (`7c66d9e1`)
- **cli**: close wssSrv before httpSrv.Shutdown so mesh relay exits promptly on cancel (`643c643b`)
- **browser**: capture CDP stderr/early-exit (30s) and unify cluster_manifest_v1 key (`c36760d4`)
- **desktop**: bump pebble-kit for 120Hz mediaqueue PLI retry and stream hub delta scaling (`8a9410dc`)
- **quota**: sanitize pre-reset history and omitted-resetAt cycle boundaries across Go, Web, Apple & Android (`e84cead6`)
- **hub**: copy-on-write remaining h.cfg.Node mutation sites to prevent data races (`b6a1a4c8`)
- **ui**: make Advanced chat detail toggle full-row clickable and add per-bot subagent model settings (`ec698048`)
- **hub**: copy-on-write h.cfg.Node in SetMeshDeviceSchedule to eliminate data race (`380f7b6e`)
- **hub**: enforce card bounds/URL safety, frame wake prompts, revoke task secrets, and handle secret dedupe/chaining (`678df0df`)
- **browser**: avoid rAF hang in background tabs and add headed Chrome E2E suite (`fb7f3caf`)
- **ui-mode**: keep all Settings categories visible and hide chat usage metrics in Focus mode (`79a37392`)
- **browser**: harden CDP dialog, flock state, refs, controls, iframes, and URL checks (`1fda6062`)
- **browser**: reject detached DOM refs as stale and add browser/card E2E tests (`9a551c59`)
- **ci**: build iOS tunnel xcframework in verify-apple and match stopped virtual engine targetState (`0772eb61`)
- **ci**: use xcode-27 for verify-apple, fix API.swift shadow, web-dist path, and flaky channel timing tests (`cfc18bb3`)
- **opencode**: isolate main-lane turns with custom Bot.Env or ExtraEnv (`daac3feb`)
- **apple**: handle .notRequired permission status in PermissionsManager (`496b9be9`)

### Performance
- **mcp**: parallelize upstream aggregator discovery/close and coalesce cold-start listing (`f55554d5`)
- **memory**: warm idle local llama-server asynchronously instead of blocking search queries (`d1c03343`)

### Maintenance
- **release**: add App Store submission kit, bilingual privacy policy, and showcase composer (`02d37691`)
- **hub**: fix load-sensitive timeout flakes and parallelize browser/node tests (`1556e077`)
- bump version to (`44a47a7a`)
- bump version to 0.3.13 (build 344) (`019a90ea`)
- bump version to 0.3.12 (build 343) (`5acb2b46`)
- bump version to 0.3.10 (build 341) (`84f86908`)
- **deps**: bump pebble-kit to 111d9e3 (`6b762e56`)

## [v0.3.9] - 2026-12-21

### Features
- **sync**: add shared VaultSecurityConfig to HubConfig and PortableBundle (`2ca999c8`)
- **chat**: implement Scheme C (pebble-rise) in-bubble streaming animation and streaming text FPS audit (`f738be51`)
- **harness**: sync 2026-12-20 model pricing, MiniMax-M3 default, and Pi/DSH installers (`8f93b63b`)
- **update**: split Host Update from local Client App Update actions (`ca86e8fc`)
- **ui**: adopt unified pebble-kit design tokens and cross-platform primitives (`a116bf71`)
- **diag**: record ttfbMs and writeErr on slow_http_api logs (`dea538c3`)
- **stage**: wire native Apple and Android PebbleDesktopHealthDock (`7a77eacc`)
- **harness**: add default-on toggle for strict config isolation (`20d50e70`)

### Bug Fixes
- **desktop**: return peer_timeout on deadline exceeded and display not_required (`9c0086d2`)
- **scheduler**: un-wedge election veto, preserve legacy lease TTL, sync host affinity, and expose veto health (`5d4a6aa9`)
- **secrets**: expose vaultItemId/forcePrompt in request_secret and handle vlt_ IDs safely (`8af198e8`)
- **routing**: forward idle next-step/card replies to sticky warm host and drain stale pending cold reasons (`71fd9386`)
- **pairing**: accept cross-app pair URIs, token/deviceName aliases, and app peerIds (`f2fdf2f6`)
- **chat**: dedupe live-turn tool footer and truncate tool chips across Apple, Web, and Android (`9312656f`)
- **cache**: treat instructions_updated and retried cross-host handoffs as expected cold starts (`397fd7ba`)
- **scripts**: guard empty GO_P_ARGS/GO_TAG_ARGS expansion for macOS bash 3.2 set -u (`3eaff74f`)
- **test**: align Android StreamDripTest burst math, add 60/120Hz cadence test, and disable Chromium headless rAF throttling (`a9d42c43`)
- **tunnel-race**: retry once on stale header timeout, raise probe headroom, and strip net/http leakage (`1a68c922`)
- **site**: sync 10 settings tabs, harnesses, secret card, health dock, tokens, version, and site-sync rule (`c8ab9d46`)
- **ci**: raise verify-cross timeout-minutes from 15 to 25 on ubuntu-latest (`09af0de3`)
- **project**: probe exhausted body budget before spawning git-receive-pack to prevent gzip-bomb 200 race (`77f7dcd7`)
- **desktop**: default to headed persistent browser for login/anti-bot and direct takeover on verification (`e4fb8eaf`)
- **desktop**: route desktop_task directly to online Mesh peers (`03e5274a`)
- **state**: preserve turn rankBits and fix model_switch miss attribution (`cd9f0ef4`)
- **sync**: stabilize mobile reconnect, retry, and mesh grace headroom (`9bd0cd77`)
- **desktop**: forward macOS doCommand keys and guard Android IME Enter/Tab (`d155e288`)
- **desktop**: prevent titlebar from overlapping remote frame in fullscreen (`681b7237`)

### Performance
- **channel**: parallelize temp git repo initialization in peer mirror stress test (`347df8ad`)
- **project**: cache and parallelize mirror branch comparisons (`4b908a5d`)
- **chat**: eliminate idle ticker wakeups on android/apple and fix headless macOS audit (`d032872b`)
- **chat**: incremental streaming bubble rendering and stable ticker loops across web/apple/android (`d17bbdc5`)
- **tunnel**: bypass h2c over native mesh QUIC streams to eliminate HoL blocking (`e3f4a4e7`)
- **ci**: scope pre-push checks, respect wrapper concurrency, dedupe ci.yml jobs (`c62a70f2`)

### Refactoring
- **docs**: modularize PEBBLE.md and pebble-setup SKILL.md into progressive-disclosure references (`7c9be1f7`)
- **ui**: migrate legacy buttons, pills, and press styles to PebblePrimitives (`20dd4bef`)

### Maintenance
- **hub**: replace polling time.Sleep with ticker to satisfy archcheck (`9597e64d`)
- **channel**: isolate PEBBLE_REMOTE_DESKTOP_TOKEN_FILE in fallback tests (`b2a03c14`)
- **apple**: sync PebbleDesktopPermission mirrors from pebble-kit 111d9e3 (`967dfbdb`)
- **pairing**: sync PebbleMeshPairing.swift and add L1 pairing pre-push trigger (`a876c77f`)
- **ci**: route verify-go-* to ubuntu-latest, keep push main runs, scope web audit, reuse web-dist (`55896f73`)
- **ci**: slim local pre-push to diff-aware fast gate and isolate stress tests (`3cd2b7e3`)
- **site**: bump site version strings to 0.3.8 (`99d0f39c`)
- **deps**: bump pebble-kit to ae82a22865cc (`107a54a8`)
- **channel**: relax LAN discovery recovery timeout under parallel -race load (`79fbc43e`)
- **desktop**: align input_overloaded expectation with non-resetting backoff (`e7ea328c`)
- **ci**: wire PebbleMacTests target and guard empty arrays in pre-push (`752ba28f`)
- **web**: restore tracked node_modules symlink (`af46015f`)

## [v0.3.4] - 2026-12-20

### Features
- **desktop-ui**: adopt Pebble connection health dock with 30s diagnostics popover (`2bcf9d8c`)
- **mcp**: slim static tool schemas and guard cross-bot Dream promotion (`6f5962ee`)
- **hub**: anchored trust=data-only compaction, lowGain loop break, cross-family fresh runtime, and 4-probe eval (`6ec88129`)
- **state**: add USD cost breakdown and cache miss attribution to context stats (`eb66a2d8`)
- **apple**: open remote desktop fullscreen in standalone 1:1 window with per-host size memory (`34db9842`)

### Bug Fixes
- **harness**: enforce strict per-harness config isolation by default (`1a00cd59`)
- **ci**: declare xcode-27 runner label and clean shellcheck lints in release.yml (`1def8bbf`)
- **ci**: grant pull-requests:read for paths-filter (`70b7b250`)
- **sync**: bound git info/refs writes and subprocess timeout to 15s and tag slow_http_api transport (`ff89bcae`)
- **sync**: harden portable timestamp comparison, starter join preview, event tie-break, and mesh bot trash sync (`640410f8`)
- **ci**: replace bash 4 mapfile with portable read loop in pre-push-check.sh (`1edaf4a1`)
- **rust**: replace broken license.workspace with license-file path matching root workspace (`8397aef8`)
- **sync**: prevent starter assistant bot mesh resurrection and tombstone bypass (`f1358f3a`)
- **desktop-ui**: sync pebble-health-dock.css amber token parity (`9554ac3c`)
- **desktop-ui**: sync aligned pebble-health-dock.css tokens (`0c6c5799`)
- **desktop-ui**: sync token-pure pebble-health-dock.css from pebble-kit (`6ead9a0e`)
- **desktop-ui**: sync i18n-clean DesktopHealthDock from pebble-kit (`6583888d`)
- **hub**: map fable/mythos aliases to claude family and guard releaseTurn close (`ea46f7bb`)
- **apple**: show measured frame latency instead of RTT in desktop top pill (`793f94e1`)
- **channel**: enforce sync GET write deadlines across gzip flush, wsNetConn, and portable export wait (`89d96e8b`)
- **apple**: use eager VStack in ChatView to prevent blank white viewport on cold-start refresh (`d28b9b27`)
- **apple**: emit integer wheel deltas and sync DesktopControlCore scroll coercion (`e7f6005c`)
- **cache**: ignore active-session and sub-task recalls in post-rotation tracking (`09d53d5f`)
- **sync**: bound GET /api/sync/{manifest,portable,vault} response writes to 10s (`ab402b4b`)
- **android**: replace unresolved PebblePalette.redInk with danger (`efe142bb`)

### Performance
- **test**: parallelize isolated multi-host/scenario tests and tighten poll waits (`5088104c`)
- **ci**: cache pebble-build-cache, drop duplicate go-build cache, optimize rust dev deps (`46eae5da`)
- **web**: shard node test runner with LPT packing and hoist pebbleCore loop math (`1bc09796`)
- **build**: parallelize Makefile/pre-push checks, add cache-friendly reverse-dep selection, and trim build-cache syscalls (`9f4cf4b8`)
- **tests**: parallelize Go test suites and cache nativecheck scans (`1e3b5f70`)

### Refactoring
- **context**: unify pricing SSOT, cap long-context cliff, retire pre_expiry_warm_compact timers (`ab3403bf`)

### Maintenance
- **hub**: remove retired pre_expiry_warm timer tests (TestFix4/TestFix5) (`5e0d9a19`)
- **apple**: sync generated pebble-kit mirrors to d1cc677 (`3a072c41`)
- **license**: update license from MIT to MIT-NC (non-commercial) (`c54828e4`)
- **license**: update license from MIT to MIT-NC (non-commercial) (`14277e54`)
- **channel**: relax 4K QUIC stream throughput floor under -race CI overhead (`dfb608e5`)
- **channel**: widen flaky -race timing bounds in desktop LAN direct route test (`8115fce9`)
- **context-cache**: add lean offline CI gates and configurable live cache probe (`ad4195cb`)
- **channel**: compute future runAt dynamically in TestRoutineDTOFieldsAndAsyncConcurrent409 (`886190f1`)

## [v0.3.0] - 2026-12-19

### Features
- **mcp**: add on-demand doc_search and discover_tools/call_tool proxy (phase 1) (`56a6e45b`)
- **stage**: refactor remote desktop controls to Scheme B1 edge sliver + drawer (`04dfa903`)
- **desktop**: wire traceId, session summaries, real decodeMs, and async focus_editable (`e38bed3e`)
- **desktop**: upgrade telemetry detail popover to 3-group flat layout synced with pebble-kit (`fbc36409`)
- **desktop**: land latency/takeover fixes, share SessionCoordinator, fix docs/worktree & bump pebble-kit (`ed7a23f2`)

### Bug Fixes
- **ci**: sync desktopVideoWorkerCore.ts from pebble-kit and stabilize ReadTask eventsPath assertion (`22fef096`)
- **desktop**: clear pending wheel accumulator on blur and add interaction parity tests (`b8057857`)
- **mesh**: close cross-host forwarding, originHost routing, and silent fallback gaps (#2-#12) (`329d2bb7`)
- **mesh**: preserve sticky host across offline flaps and aggregate/forward secret_requests (`9bdc1393`)
- **desktop**: classify CGNAT/Tailscale mesh peers as ClassTailscale and bump pebble-kit to a3d38e8 (`fd01b54f`)
- **desktop**: prevent pointer offset after window switch (`aca4dab3`)
- **tunnel-race**: skip harness checks on /api/health probe and sanitize probe errors (`e136e3bf`)
- **desktop**: bump pebble-kit to 1c64264, use host Unix ms in node video pong, update pong tests (`83aa50a6`)
- **channel**: bump pebble-kit to 2ec63d9 and return host Unix ms in V2PongMsg.TS (`841e7249`)
- **channel**: exclude human-approval long-poll routes from slow_http_api warnings (`21f9fb39`)
- **hub**: release taskRuns on waiting/completed persist and defer configPersist timer during batch (`f3bccf48`)
- **android**: replace unresolved PebblePalette.go with accent/onAccent (`aa2a13b9`)
- **desktop**: bypass remote desktop fallback when v2LocalHooks is set (`a70ae333`)
- **context**: sync session telemetry across hosts, keep context ring visible, and stream live usage (`8f779e3c`)
- **desktop**: sync pending takeover requests across mesh nodes and forward resolve (`bc3c13a5`)
- **approvals**: sync pending questions and approvals across mesh nodes and forward replies (`923a597a`)
- **secrets**: propagate pending secret_requests across mesh nodes and forward respond (`9efb3e47`)
- **mesh**: guard url.Parse hostname extraction to http/https schemes (`91dfa91e`)
- **hub**: wait for taskRuns cleanup in WaitTask before returning terminal task (`3264e4c0`)
- **web**: declare buttons and buttonsSet on DesktopV2InputEvent (`36344688`)
- **desktop**: retry invalidated singleflight peer dial and log mesh start errors (`6047f3ca`)
- **ci**: use shell: bash for pebble-kit SSH setup on Windows runners (`cdb0ca59`)
- **desktop**: count only PacketVideoFrame in framesSent and pin pebble-kit 86427270eeda (`bc991d74`)
- **desktop**: debounce QoS/IDR, prefer Chrome, HUD health, drag-after-reconnect, pin pebble-kit 684183089636 (`a5d95033`)

### Performance
- **test**: cache SQLite schema template in tests, isolate proxies, skip 100s WAL bench in -short (`77737cae`)

### Refactoring
- **desktop**: bump pebble-kit to 5cc2a5a, sync Apple/Web/Android cores, deduplicate DesktopControlClient (`de409ec7`)

### Maintenance
- **ci**: append purego tag to pre-push go vet on headless Linux without GTK4 (`4b276644`)
- **deps**: bump pebble-kit to ca2cff3 (relay frag, dual-stack, pacing, reachability) (`a902c91a`)
- **channel**: relax LAN peer recovery deadline under -race (`3694e889`)
- **gomod**: remove legacy pebble-kit relative replace directive (`6e378772`)
- **gomod**: complete polyrepo contract migration and ci hardening (`2fef6a54`)
- **sync**: resync PebblePermissionDragGuidePanel from pebble-kit (`ade2a1d1`)
- **ci**: configure GOPRIVATE and SSH insteadOf for private pebble-kit (`18358b16`)
- **gomod**: add go.work.example, relative-replace guard, and renovate.json (`47411e09`)
- **ci**: add generated mirror anti-drift gates and pebble-kit go.mod lag check (`64f698f8`)
- **sync**: resync Apple SDK mirrors from pebble-kit and move dark quota colors out of generated PebbleThemeCore.kt (`18995fce`)

## [v0.2.328] - 2026-12-19

### Features
- **quota**: add privacy toggle to scramble and blur account names and emails (`d3e20a3f`)
- **cluster**: clusterFingerprint split-brain veto, lease renewal, schema veto, and client mesh fallback (`169e14ab`)
- **scheduler**: veto takeover on excessive peer clock skew (>60s) (`607baaca`)
- **scheduler**: fail-closed leader election, version veto, and anti-catchup guard (`a4e9dc19`)
- **desktop**: replace mobile draft input box with zero-footprint direct keyboard bridge on iOS and Android (`87562447`)
- **mesh**: migrate to canonical pebble://mesh/ URL scheme with auto-upgrade on connect (`78c74e82`)
- **desktop**: add 120Hz FPS selector across Web, Apple, and Android for dual-app parity (`7b232b62`)
- **auth**: open /api/settings to all regular bots with approval gate and return detailed 403 reasons (`a409ecc4`)

### Bug Fixes
- **ci**: harden compaction 403, self-control frame, codex resume & pre-push timeout (`2f72ca91`)
- **quota**: use click-to-expand, Plan B palette, taller chart with hover readout (`6e609e10`)
- **harness/pi**: fail fast on zero-progress first-response hang (90s default) (`ecc98745`)
- **apple**: fall back to legacy mesh:// when tunnel race rejects canonical pebble://mesh/ (`78ecfd3d`)
- **mesh**: add join-request expiry countdown, auto-dismiss, and stale 404/409 cleanup (`35a1fa1f`)
- **mesh-connect**: reject 401/403 in tunnel race probe and avoid aborting multi-host race on sibling 401 (`738e4d06`)
- **apple**: auto-upgrade legacy tailcat:// saved server addresses to WAN-capable mesh:// links (`c9ccd589`)
- **apple**: sync DesktopQoSController.swift from pebble-kit for fps parameter (`8db49533`)
- **apple**: resolve iOS chat scroll overshoot, bubble layout/truncation, and streaming/composer lag (P0-P2) (`4c53f8bf`)
- **syncer**: harden conflict lifecycle, racy-second hash cache, and add stress suite (`1bdd265a`)
- **desktop**: align 6x zoom cap and container-bounded pan clamping across Apple and Web (`f510f764`)
- **clients**: prevent premature connecting banner and loaded-thread loading spinner (`ef3d310e`)
- **site**: anchor mobile hero confetti ribbons cleanly above bot parade (`819bfe4f`)
- **mesh-connect**: prefer LAN direct peers over WAN in tunnel race and show actual connected host (`c218dba9`)
- **quota**: aggregate online mesh peers/hosts across Apple, Android, and Web (`ad4a940e`)

### Performance
- **state**: consolidate timed ID generators into single-alloc stack helpers (`3d30ddbd`)
- **channel**: wire startup prewarm for settings topo and bootstrap subcaches (`ad051815`)
- **bootstrap**: parallelize activeBot load, prewarm bootstrap subcaches, and eliminate cluster status cold-start stall (`231cbe99`)
- **channel**: add SWR singleflight cache and parallel hedged peer race for /api/models and /api/settings (`34c7417b`)
- **desktop**: add active-stream frame throttling, SWR parity, and peer fallback routing (`e8957f99`)
- **desktop**: bump pebble-kit to 37cb418 and sync zero-alloc 120Hz Android decoder (`9474aaee`)
- **ci**: reuse shared Xcode DerivedData/SPM cache and skip cross-compile on test-only Go edits (`402775aa`)

### Refactoring
- **apple**: sync viewport drift and unify direct keyboard bridge via pebble-kit (`6e7afb17`)

### Maintenance
- **channel**: reuse shared r21PercentileDuration helper across R21 E2E tests (`bac24666`)
- **deps**: sync pebble-kit to 2a747a9 (`830fe315`)
- **apple**: sync nativecheck:allow on PebbleDirectKeyboardBridge and pin pebble-kit v0.3.1-0.20261218234527-f7129beca153 (`59bfcdb4`)
- **deps**: pin pebble-kit v0.3.1-0.20261218233900-cbdd5bf2b397 (`3b8ebda8`)
- **web**: sync terminalWriteBatcher.ts from pebble-kit (`56037c80`)
- **desktophost**: widen TestStartLocalDoesNotBlockOnSlowSettings ceiling for loaded CI runners (`0005df50`)
- **deps**: sync pebble-kit to c73c724 (`33f0138c`)
- **ci**: stabilize web perf benchmarks and R19 warm-manifest prewarm assertion (`22f01a8d`)

## [v0.2.325] - 2026-12-18

### Features
- **metrics**: compute TPS from net model generation duration (`352e1bab`)
- **site**: auto-detect browser language with persistent manual override (`f57c3934`)
- **auth**: grant Chief bot token admin-equivalent Hub permissions (`bf80ba18`)
- **security**: wire RedactWriter on envRefs streams, sync WinWindowControls, add 120Hz displayLink hint and win-syso check (`bab1de25`)
- **clients**: unify fatal WS fail-fast, honest reconnect progress, and 401 refresh via pebble-kit SSOT (`6035937b`)
- **vault**: add biometric/passcode lock parity and host owner auth gates (`a1f2d7ed`)

### Bug Fixes
- **site**: restore blackout-to-reveal intro and align mobile opening parade with desktop (`b3e65fdb`)
- **chat**: keep pre-steer tool history between messages and unwrap live tool text (`c9e54550`)
- **sync**: supersede duplicate unresolved conflicts per path and deduplicate iOS banner (`408b957e`)
- **hub**: pass bot.Model when resolving context window after model switch (`56ab3428`)
- **harness**: align warm-compact UI, guard Windows install, add workload MCP tools, fix steer fallback (`7faedcfa`)
- **site**: enable hero BOT splash parade animation on mobile viewports (`0f1f9576`)
- **mesh**: mount T2/T3/T4 fallback listeners, emit ?ep= endpoints, keep relay/tailcat in MultiProtocolDialer, and add mesh status CLI (`cd0fc680`)
- **vault**: harden browser extension PSL/HTTP/TTL capture and Apple AutoFill LAContext + origin validation (`a7df220a`)
- **channel**: use atomic manifestHTTPPayload slot in scheduleManifestPrewarm after rebase (`1bc04245`)
- **apple**: pass maxWaitMs: 3000 to DesktopHostManager.waitUntilReady (`c16a1b26`)
- **syncer**: exclude volatile tmp, lock, swap, and SQLite session files from workspace sync (`2d01057b`)
- **web**: use APIError in VaultTab owner-auth error mapping (`e0d68537`)
- **auth**: block upstream peer 401 passthrough and refresh local/external tokens on 401 (`470d3e34`)
- **sync**: preserve individual SSE events on WAN bursts and widen mesh sync timeout (`24dbf6bb`)

### Performance
- **android**: filter unreachable Tailscale CGNAT 100.64/10 on pure cellular without VPN (`f3a08850`)
- **lan-connect**: 3-tier cached LAN racing, 0ms Bonjour/NSD matching, and parallel mDNS tunnel recovery (`41d2c781`)
- **android**: skip unreachable private LAN targets on cellular and reconnect on network switch (`4ef8f9c3`)
- **desktop**: lock-free fallback token/peer caches, skip doomed local capture/input, and fix non-darwin fallback (`5b4dfebe`)
- **sync-api**: optimize manifest, cluster status, portable export, and mesh sync hot paths (`f61ba4e0`)
- **channel**: wire SyncWithPeer and single-tx ImportSyncDelta into peer sync & delta handlers (`4654d769`)
- **channel**: debounce manifest prewarm, coalesce async memory disk sync, and add gzip/empty-delta fast path for vault sync (`e35e0897`)
- **state**: single-tx ImportSyncDelta, coherent sync_files cache & no-op batch filtering (`d47d6f4f`)
- **project**: add stat-validated singleflight info/refs cache with lazy gzip and ETag (`4bf0a275`)
- **syncer**: add unified SyncWithPeer, portable short-circuits, and dir-mtime listing cache (`daaf8970`)

### Documentation
- **site**: sync multi-protocol mesh copy across EN/zh-CN READMEs and promo site (`0abe79a7`)

### Maintenance
- **deps**: bump pebble-kit to c058831 (`a426bf53`)
- **android**: deflake wall-clock speedup assertions across perf benchmark suites (R2-R8, R18) (`832eab07`)
- **ci**: harden pre-push-check timeout/gradle cache and add origin sync guard to deploy targets (`b701d17c`)

## [v0.2.324] - 2026-12-18

### Features
- **quota**: redesign quota page with burn curves, uniform pace, API estimates, and per-machine accounts (`1b5f6e27`)
- **apple**: bridge elastic spring split & bubble reflow onto native NavigationSplitView (`fea8bee1`)
- **wakeup**: add deferred and dependency wakeups across backend, MCP, and clients (`833dfa9f`)
- **tunnel**: integrate pebble-kit multi-protocol mesh and shared media queue (`f73d6254`)
- **android**: migrate H264SurfaceView to shared PebbleAsyncVideoDecoder and DesktopV2WireCore fast parsers (`089699a6`)
- **web**: adopt unified desktopVideoClientCore and zero-alloc control fast paths (`a68d677d`)

### Bug Fixes
- **desktop**: bump pebble-kit NVENC VBV IDR cap and use 10s WAN write deadline on local v2 WS (`5c60b1da`)
- **ci**: use SyncConfigSnapshot in handleDesktopTargets, document wakeup MCP tools, and deflake webPerfR16 wall-clock assertions (`88257b8d`)
- **apple**: prevent divider desync and main chat jump on split drag (`96e6e7ea`)
- **apple**: prevent chat scroll jump on split drag release via constrainBoundsRect & settle window (`64d6748a`)
- **apple**: enforce elastic split hard bounds on Stage & Main, fix inset-aware scroll anchor (`7d8a004e`)
- **sync**: guarantee WAN burst delivery and pre-warm sync manifest (`e969f6f2`)
- **apple**: lock Stage chat scroll anchor on split drag & tune 120Hz horizontal elasticity (`bf3d39bb`)
- **apple**: remove vertical shift/scale from elastic split thread inertia (`b451bb09`)
- **harness**: add host auth sidecar sync and pool invalidation across pi, codex, qoder, agy, and custom ACP (`40a2682b`)
- **ci**: deflake live turn chunk coalescing test and add local pre-push check (`ea27afa6`)
- **r18**: sync PebbleThemeCore colorFromHex format and annotate bench sleep (`c25d2649`)
- **harness**: sync agy unified OAuth tokens and invalidate stale auth files across harnesses (`b693e367`)
- **desktop,sync**: raise WAN mesh video write deadline and sync timeout, bump pebble-kit NVENC VBV cap (`4f9da07f`)

### Performance
- **wakeups**: add write-through pending index, reverse watchers, and O(1) cycle/status hot paths (`fceda317`)
- **apple**: eliminate Stage split stepping with 120Hz CADisplayLink, in-place TextKit & off-screen culling (`76419cf7`)
- **apple**: eliminate per-bubble 120Hz fan-out & quantize TextKit during Stage split drag (`315ed9b4`)
- **web**: optimize R18 thin-shell hot paths (harnesses, projects, hashRoute, api, shortcuts, search, avatar) (`b20ea515`)
- **android**: round-18 thin-shell hot-path & Compose stability optimizations (`42d099b0`)
- **apple**: Round-18 thin-shell optimizations across Markdown, StageTaskView, Grid WS, and Store (`4f6f0f9f`)
- **r18**: mesh sync cooldown+singleflight, peer raw JPEG passthrough, prepared inflight/ripple SQLite, stat-cached skills, idle terminal fast-path & zero-copy MCP offload (`eb441acd`)
- **r18**: coalesce mesh sync, incremental push cursor, fast unicode/search/path/project validators (`7a1c870b`)
- **sync,desktop**: integrate pebble-kit ms primitives to eliminate HoL blocking and timer stacking (`ea751970`)
- **web**: Round 17 thin-shell hot-path optimizations (`caa3cb12`)
- **apple**: R17 UTF-8 parsers, fast SSE tool decode, and bounded menu/activity planners (`e2c6819d`)
- **r17**: cached git proxy, memchr portable scan, prepared SQLite hot paths, config fsync skip & concurrent node broadcast (`c2b60f5d`)
- **hub,harness,memory,eventlog,scheduler,project**: R17 async portable sync meta, hashed n-gram index, fast-path syscalls & pooled CBOR (`11a0f6d9`)

### Refactoring
- **channel**: unify local Desktop V2 control, StillJPEG loop, InputDispatcher, and PriorityWSWriter onto pebble-kit/desktop/v2 (`5b13fb30`)
- **apple**: share pebble-kit DesktopControlCore (HID priority, BoundedPingTracker, R17 fast parsers) and split DesktopFileTransferClient (`18f360be`)
- **desktop/v2**: delegate local V2 video and JPEG streaming to pebble-kit/desktop/v2 (`07841a7a`)
- **android-audio**: switch DesktopAudioClient to canonical PebbleDesktopAudioClient (`dcdfe3c1`)

### Maintenance
- **hooks**: align pre-push-check with CI, worktrees, and Linux hosts (`4e50c795`)
- bump version to 0.2.324 (build 326) (`46e9e475`)
- **channel**: satisfy async sleep archcheck in WAN burst sync tests (`b724dabe`)
- **deps**: bump pebble-kit to 4b6b8b3 (2s FFmpeg GOP) (`bfd2201f`)
- **channel**: skip async cursor_shape frames while reading owner input_ack (`cebac2b2`)
- **android**: stabilize R18 materializeEntries benchmark against JVM GC jitter (`03d5c088`)
- **pebble-kit**: sync R18 shared Apple/Android/Web SDK optimizations (`a3e33002`)
- **deps**: bump pebble-kit to fix Predator Linux NVENC & 664KB IDR EOF loop (`369dfbe4`)
- **deps**: pin pebble-kit v0.0.0-20261218114035-8c9e4618087e (`1fc403c0`)
- **ci**: remove Xcode Cloud scripts and manifest in favor of GitHub Actions (`9d2185e1`)
- **pebble-kit**: sync R17 crash-safe diaglog & Apple audio/wire SDK updates (`9e874c97`)
- **pebble-kit**: sync R17 shared Android/Web/diaglog SDK optimizations (`1123686e`)

## [v0.2.309] - 2026-12-18

### Features
- **mesh**: wire startup schema migration, signed PeerCard auto-upgrade, and upgrade-status API (`bf9a30c7`)
- **apple**: wire canonical DesktopAdaptiveInput and DesktopCursorAndViewport from pebble-kit (`fd7225b1`)
- **harness**: weekly upstream sync and compatibility updates across all 14 harnesses (`634a2a9c`)

### Bug Fixes
- **ci**: allow synced DesktopStreamPrewarm in archcheck, stabilize R6 Android benchmark bounds, and guard macOS MetricKit callback (`38be63b8`)
- **ci**: close WS reconnect outboundQueue TOCTOU race and relax Android model-picker CI speedup floor (`41cd0b43`)
- **cache**: satisfy archcheck sync, explicit timing:now in compaction tests, and manual probe ForceDeterministic (`3d1d4106`)
- **hub,memory**: stabilize KV cache prefixes, compaction staging, and Gemini thinking-level detection (`f251e1ae`)
- **harness**: resolve P0/P1/P2 prompt caching and cache telemetry bugs (`a262774c`)
- **cachewindow,state,execplane**: warm-host routing affinity, 2026 provider priors, prober/anchor math, and state telemetry accuracy (`c361cb90`)
- **mcp,config,pebbleapi,vault**: eliminate prompt-cache invalidation across tools/list, opencode.json, token rotation, and vault SKILL.md (`c147fe34`)

### Performance
- **web**: R16 zero-alloc fast paths for liveTurn, hubSync, tasks, virtualWindow, and chatCache (`d7be7956`)
- **android**: round-16 palette cache, single-pass ripple, mesh hint cache, zero-formatter helpers, IO offload & Compose @Immutable (`0187d45e`)
- **apple**: Round-16 hot-path optimizations for SSE, Markdown, Terminal, HistoryCache, and ISO/slug helpers (`0fd3c260`)
- **channel,config,state**: R16 lock-free portable cache, pooled sync PUT/digests, gzip bypass & prepared SQLite hot paths (`df64d997`)
- **r16**: slash sync manifest, portable bundle, memory disk sync, and eventlog decode latency (`48992c4a`)
- **r16**: zero-alloc node/desktop codecs, slab tailcat reads, SWAR terminal redaction, SIMD push preview, pooled CDP/MCP hot paths (`adf1f62d`)
- **mesh**: cache local peer card & pre-encoded upgrade-status JSON (>400x) (`c2ca8e3c`)
- **web**: Round-15 hot-path optimizations for cache, drafts, liveTurn, desktop input, inlineImages & autocomplete (`102fcc48`)
- **android**: Round-15 zero-copy V2 video, coalescer, proxy, LiveTurns, URL/LAN parsers & @Immutable sweep (`8653a908`)
- **apple**: Round-15 audio buffer pooling, zero-copy grid frames, V2 wire & timeline incremental updates (`2135e514`)
- **channel,config,state**: bound sync body read deadlines, eliminate reflection/regex hot paths, and prepare SQLite statements (`78ba477a`)
- **r15**: optimize portable sync locks/glue, zero-regex PDF/CSV/YAML/ACP, and pooled ref/blob hot paths (`bbd85cea`)
- **r15**: zero-reflection MCP/node codecs, SIMD terminal/CDP scans, lock-free tailcat, fast APNs/LaTeX (`a2339413`)
- **eventlog,syncer,config,project**: hot-path indexing/caching and cleanup (daily audit 2026-12-18) (`24c56fc1`)
- **web**: Round-14 hot-path optimizations for Desktop V2 video, base64, markdown, memory, tasks & bot layout (`af0741a4`)
- **android**: Round-14 hot-path optimizations (zero-regex, O(limit) cache, zero-formatter, Compose stability) (`6b637a5a`)
- **apple**: Round-14 hot-path optimizations across store, proxy, markdown, and desktop control (`e8c6845b`)
- **r14**: prepared state queries, zero-goroutine warm bootstrap, fast config scans, pooled pebbleapi (`6ccb45b9`)
- **r14**: zero-regex parsers, fast Codex stream decode, bounded memory top-K, and zero-alloc HLC/conflict hot paths (`1a3d9f88`)
- **r14**: eliminate reflection codecs & lock contention in node, desktop, browser, push (`2caa968a`)
- **cachewindow,execplane,mcp,harness,hub,state**: wire Wave-1 cache APIs and optimize hot paths (`74219aef`)

### Refactoring
- **desktop**: delegate V2 files/audio server and Android MediaCodec tuning to pebble-kit (`4075899e`)
- **web**: reuse pebble-kit desktopVideoWorkerCore in desktop video worker (`869f544c`)
- **dedup**: wave 7 pebble-kit vault alias, apple desktop kit sync, and theme/tooling dedup (`7f856321`)

### Maintenance
- **rust**: remove duplicate pebble-mesh and unused pebble-vault crates (`41041f6c`)
- **deps**: bump pebble-kit for APFS canonical path deduplication (`9ad9eaad`)
- **sync**: sync cross-bundle drag guide and tailcat port from pebble-kit (`12558d6c`)
- **sync**: align Apple desktop kit files verbatim with pebble-kit and deduplicate platformSupportsHardwareHEVC (`59d7c80a`)
- **sync**: sync PebbleDesktopPermissionsCoordinator auto-reload loop fix from pebble-kit (`42a8d2ec`)
- wire pebble-kit DesktopStreamPrewarm and DesktopQoSController (`382dfbf7`)
- **sync**: re-sync site/pebble-core.js via sync-avatar.sh and bump pebble-kit pin (`651e2f2b`)
- **release**: sync pebble-kit f617298 and bump version (`ebc7528c`)
- **pebbleapi**: guard mock server state with mutex for parallel ReadTask/ReadRipple (`4ab5a7e7`)

## [v0.2.305] - 2026-12-18

### Bug Fixes
- **web**: stabilize webPerfR5 virtual scroll benchmark against CI jitter (`5c5655cb`)
- **ci**: eliminate tunnel race hook data race, 4K QUIC stream drop starvation, and Android R6 perf flake (`eec51423`)
- **model-picker**: default to active model, show thinking level, harden & 100x speedup (`0a632f7a`)

### Refactoring
- **desktop**: replace legacy internal/desktop mirrors with pebble-kit/desktop alias (`b8d5d9af`)
- wave 6 deduplication onto pebble-kit v2wire, Apple runtime, and tooling (`11b1cea6`)

## [v0.2.303] - 2026-12-18

### Features
- **harness**: add copilot/kimi/qwen/minimax ACP harnesses and custom ACP support (`6d232e36`)
- **context**: Phase 3 UI slimming, clickable context ring /compact, and sleep-time compaction distillation (`f496a57f`)
- **context**: unify cold-boundary compaction, compact_context MCP tool, output offloading, and mesh sync (`7051dab3`)
- **sync**: sync global defaults, desktop worker, compaction settings, and desktop target across mesh (`feb4acc4`)

### Bug Fixes
- **ci**: stabilize desktop frame cache TTL, intranet peer rejection read, and web audio perf check (`d7cfb25a`)
- **ci**: prevent runnerd detach prompt cancellation and syncer SyncConfig data race (`11ab9ac1`)

### Performance
- **web**: round-13 hot-path optimizations across markdown, timeline, video, search, and UI helpers (`ae2f6010`)
- **android**: Round-13 zero-regex hot-path scanners, zero-Formatter helpers, and Compose stability (`1cfd5fb9`)
- **apple**: Round-13 zero-regex, UTF-8 streaming, and SwiftUI hot-path optimizations (`06024ac2`)
- **state,channel,config,pebbleapi**: eliminate cluster/sync cache busting, serve vault deltas from snapshot, prepare sync SQLite statements (`e8c09862`)
- **r13**: optimize syncer manifest/hash hot paths, hub portable lock contention, memory tokenizer, and ACP RPC marshaling (`7a75150b`)
- **r13**: zero-reflection WS/CDP codecs, tail-windowed terminal reads, and desktop hot-path alloc/lock optimizations (`a33a93ce`)
- **android**: outline non-ASCII encodeURIComponent cold path and stabilize PairingFastPathTest (`1c8cc878`)
- **web**: round-12 hot-path optimizations across audio/video, theme, cache, tasks, bot search, sync, and SSE (`94cbed42`)
- **android**: Round-12 zero-JSONObject terminal codec, zero-regex error/markdown/slug/URI scanners, and Compose stability (`250574db`)
- **apple**: Round-12 zero-regex, O(1) streaming & SwiftUI hot-path optimizations (`2b7bb3bc`)
- **r12**: optimize state prepared queries, channel middleware, pebbleapi query paths, and config validation (`01d50261`)
- **r12**: optimize hub, harness, eventlog, memory, syncer, scheduler, durable, execplane, and runnerd hot paths (`b3a17ee2`)
- **r12**: eliminate regexes, O(N^2) loops, and hot-path allocs across desktop, terminal, node, push, cachewindow, and browser (`9ce80860`)
- **web**: Round-11 hot-path optimizations across desktop stream/HID, markdown, liveTurn, search highlight, and SSE chunking (`f8c0ba81`)
- **android**: Round-11 hot-path optimizations (Models, Annex-B NAL scan, Markdown, Store merges, Search, StageTaskView) (`dae7d529`)
- **apple**: Round-11 hot-path optimizations (vDSP PCM, memchr diff/lines, zero-regex parsers, math/error caches, Schwartzian bot sort) (`35aabfbe`)
- **state,channel,pebbleapi**: round-11 index, cache, prepared stmt, and zero-alloc query optimizations (`b2797bdd`)
- **r11**: eliminate lock contention and hot-path allocations across 9 internal packages (`75411c0a`)
- **r11**: zero-reflection codecs and hot-path streaming optimizations across hub runtime (`0a345e92`)
- **sync**: accelerate mesh config & bot model/thinking sync with async persist, single-bot delta push, and workspace-glue skip (`6ce2c8fe`)
- **web**: round-10 zero-copy desktop audio/HID, O(N) multi-backtick markdown, and UI hot-path caching (`85d7c8b8`)
- **android**: round-10 hot-path optimizations across desktop, markdown, error parsing, and disk cache (`9bb8a794`)
- **apple**: Round-10 SIMD scanners, zero-copy cache keys, and hot-path caches (`c8113f81`)
- **desktop,desktophost,terminal,browser**: R10 hot-path zero-copy PBV1, zero-regex redaction, AX/target/loopback optimizations (`4cbd5aa0`)
- **r10**: cache vault/cachewindow/deliveries reads, O(log N) obs pruning, zero-alloc estimator & runtimeenv hot paths (`bdd1756c`)
- **channel,pebbleapi,protocol,push**: round-10 zero-alloc hot paths, pooling, and wire reuse (`5b934492`)

### Refactoring
- **diaglog,cli,ui**: replace legacy hub log tags with peer/pebble across mesh (`d9f44dee`)
- **android**: adopt pebble-kit DesktopV2WireCore and bump pebble-kit pin (Wave 4) (`4893427d`)
- **mesh**: collapse mesh profiles onto pebble-kit ProfileStore and sync diaglog (`c8669b46`)

### Maintenance
- bump version to 0.2.301 (303) (`8501eeaf`)
- **dedup**: Wave 5 adopt pebble-kit Apple mesh/pairing and Web V2 wire core (`86c25f63`)
- bump version after mesh log tag cleanup (`138c9f90`)
- bump version to 0.2.298 (`c50962be`)
- bump version to 0.2.297 (299) (`ac1fc9c9`)
- bump version to 0.2.296 (`59285cd0`)

## [v0.2.294] - 2026-12-17

### Bug Fixes
- **ci**: isolate darwin+cgo desktop R8 screenshot tests and relax R7 liveTurn CI speedup floor (`13fc3e8a`)
- **ci**: remove stale Hub.HostID cache, skip unix-only update prewarm test on Windows, and harden R5-R7 perf benchmark thresholds (`abd25857`)
- **channel**: use pebble-kit/mesh import in peer_harnesses.go after merge (`49e81584`)
- **project**: support multi-root repositories during project attach (`febd72c0`)
- **hub**: preserve runtime session and prompt cache across thinking-level switches (`29c33684`)
- **sync**: sync bot harness, model, and modelOptions across mesh peers (`b4e9799d`)

### Performance
- **web**: round-9 markdown linear scans, streaming memo stability, and hot-path optimizations (`9043f285`)
- **android**: round-9 hot-path optimizations across store, formatters, markdown, and desktop (`9e66f7dd`)
- **apple**: Round-9 UTF-8 streaming, SSE diffing, Markdown & UI hot-path optimizations (`f68da988`)
- **bot-hub**: optimize project mirrors, worktree, mcp, tunnel, intranet, and vault (`5e032e20`)
- **runtime-engine**: eliminate hot-path allocs across harness, memory, eventlog, durable, execplane, and runnerd (`de2e47f4`)
- **hub,syncer,cluster,update**: R9 hot-path pooling, lock-free cache, typed turn events, and fast safe-join (`6cdacd01`)
- **web**: stabilize StageShell/App memos, eliminate O(N^2) markdown/hubSync paths, cache toolSummary, and stop VaultTab/SSE churn (`8cfaadb7`)
- **android**: Round 8 hot-path, Compose, HTTP, Markdown, and SSE optimizations (`38a02be5`)
- **apple**: optimize R8 desktop/terminal hot paths, i18n/clock formatting, and SwiftUI filter/lookup scans (`3f65607c`)
- **channel,api,protocol,cachewindow**: r8 portable cache, frame fast-path, middleware & alloc optimizations (`fe16044b`)
- **desktop,desktophost,browser,terminal,push**: zero-fork macOS native frame capture and hot-path alloc reductions (R8) (`b1f0cddf`)
- **r8**: cache sync_files & portable meta, offload RO SQLite queries, and eliminate hot-path regex/allocs in state, config, runtimeenv, and node (`ff945fcd`)
- **web**: compile i18n templates, eliminate O(N^2) markdown/liveTurn paths, cache theme formatters, and stabilize App/stage memos (`ba7902f7`)
- **android**: round-7 store indexing, SSE burst coalescing, direct control JSON, single-pass timeline, and formatter/Compose hot-path optimizations (`190f841a`)
- **apple**: optimize R7 SSE chunk framing, JSON codec pooling, zero-regex helpers, Palette cache, and O(1) store lookups (`59971018`)
- **core**: optimize hot paths in hub, scheduler, mcp, eventlog, memory, and harness (`29d5ff5b`)
- **r7**: optimize worktree git batching, durable stores, vault search/crypto, intranet, runnerd, and fetchutil (`7fa46ac3`)
- **r7**: eliminate live slow HTTP spikes on self-bundle, sync manifest, and mirror digests (`696d0fe4`)
- **web**: optimize R6 terminal batching, desktop audio/grid, task/sidebar sorting, and vault search (`89421e33`)
- **android**: round 6 hot-path optimizations across markdown, api, workspace, settings & bot list (`bb404163`)
- **apple**: zero-regex markdown parsing, O(N) inline delimiter guard, O(1) bot lookups & formatter/symbol caches (`786921ce`)
- **r6**: optimize state caches, node WS/lookup, pebbleapi, protocol, config, push, and browser hot paths (`dd4469c0`)
- **desktop,terminal**: eliminate frame cache bypass, CGo display churn, and O(N) PTY/ANSI bottlenecks (`6f5363de`)
- **web**: optimize R5 streaming markdown, virtual scroll, Intl caching, and SSE re-renders (`71eaa59e`)
- **android**: optimize markdown block parsing, terminal/grid coalescing, V1/V2 video hot paths, and Compose state churn (`5b15944e`)
- **apple**: eliminate per-frame desktop copies, coalesce terminal IPC, cache quota formatters & O(1) bot lookups (`de755bb0`)
- **runtime-core**: optimize hot paths across runtimeenv, worktree, durable, execplane, runnerd, mcp, vault, scheduler (`f4b54356`)
- **update,net**: parallelize self-bundle zip, add singleflight/prewarm, and eliminate network hot-path allocs (`08230dac`)

### Refactoring
- Wave 2 deduplication onto pebble-kit (owner_auth, speedtest, Android multicast lock) (`8f43e341`)
- **mesh**: remove local-device badges and unify peer routing across backend, Web, Apple, and Android (`d9ab5519`)
- **mesh**: replace duplicated internal/mesh with github.com/jarvisluk/pebble-kit/mesh (`26f68ec1`)
- **kit**: adopt pebble-kit diaglog, secretstore, pairing, wailskit and WCAG AA tokens (`49f622b8`)

### Maintenance
- **web**: replace locale/SIMD-sensitive R6/R7 microbenchmark speedup floors with non-regression bounds (`68554ef3`)
- **dedup**: adopt pebble-kit checkkit/paths and sync diaglog & stage-chrome drift (`79ca0818`)
- **update**: skip unix-only PrepareSelfBundle test and benchmark on Windows (`6ec92997`)
- checkout private pebble-kit with PEBBLE_KIT_DEPLOY_KEY (`0676c41f`)
- **ci**: fix Windows double-close panic and stabilize Web/Android/Go perf tests (`f9cc75a1`)

## [v0.2.289] - 2026-12-17

### Features
- **ui,pi**: keep thinking level always configurable and expand active model on open (`0e85d950`)
- **site**: reuse canonical pebble-motion.css, showcase 3-node Remote Desktop connect, and cross-link Remote Desktop site (`c5195ea1`)
- **mesh**: unified QR auto-direction, pull-enroll, multi-client approval/conflict UI, and per-Mesh profile backup/switch (`9ecfd84f`)
- **desktop**: 4-tier resilient mesh HID routing and compact binary fastpath (`185e48fa`)
- **quota**: add disk SWR cache, client persistence, and collapsible per-machine view (`1f60c8eb`)
- **desktop**: add Launch at Login toggle and windowless menu-bar startup (`ad08c247`)

### Bug Fixes
- **apple**: restore windowed VStack and numeric bottom scroll to prevent iOS blank chat (`6284c66c`)
- **hub**: harden mesh project RPC slice COW and stream/exec timeouts (`f8699279`)
- **desktop**: sync zero-fork SCK JPEG from pebble-kit and enforce desktop SSOT guard (`054abb17`)
- **cli**: scope local external agent vault token fallback to vault/health endpoints (`d36017d6`)
- **hub**: route cross-node project RPCs over QUIC Mesh (`8c20ad8e`)
- **harness**: harden Claude, Codex, OpenCode, Pi, ACP, and DSH cache, resume, pool, and token accounting (`86560203`)
- **apple**: prevent window-drag hijack, add 120Hz drag fastpath & button-bitmask resilience (`17333f9a`)
- **agy**: preload host MCPs synchronously via ACP and reuse warm process on MCP-only env changes (`5c583460`)
- **agy,cachewindow**: keep stable pebble MCP name in ACP and harden TTL learner against sporadic misses (`3545a485`)
- **ui**: standardize empty-state icon sizing across Apple and Android clients (`b6587dce`)
- **apple**: eagerly materialize Stage sidebar chat and remove conflicting scroll hacks (`2afc59f1`)
- **ci**: prefer Chrome on Linux in web-layout-audit and stabilize StageNavPerfTest with median sampling (`22e0904f`)
- **apple**: restore full-width top hairline, native collapsed toolbar spacing, and sidebar chat materialization (`611fe2cf`)
- **apple**: restore native NavigationSplitView Liquid Glass sidebar and toolbar spacing on macOS Stage (`5f16c84b`)
- **apple**: align macOS Stage toolbar with elastic sidebar divider and top hairline (`d09bfebe`)

### Performance
- **desktop**: eliminate 5-10min soak stutter, HID wake lag, QoS drift & mesh GC churn (`7cd6506d`)
- **syncer,eventlog,project**: eliminate hot-path subprocess, reflection, gzip, and SQLite churn (`eae3116f`)
- **harness,cachewindow**: eliminate hot-path scans, disk re-reads, regex overhead, and streaming allocs (`a6a60bdc`)
- **memory,channel**: cache index/status/ngrams, media/file ETag+bytes, RWMutex tickets, zero-copy SSE (`80dad758`)
- **apple**: instant UI desktop connect prewarm and progressive first paint (`b3fbe09a`)
- **mesh,channel**: enforce absolute LAN direct routing and sub-10ms desktop route selection (`c54458de`)
- **desktop**: pre-warm macOS SCK/VT capture, instant Frame-0 blast, and startup RTT grace (`5dd729c8`)
- **mesh,desktop**: sync pebble-kit RDP extreme-100x optimizations (f6e4651) (`02c10b78`)
- **state,hub,channel**: optimize hot SQLite queries, live-turn streaming, and peer state cache (`a5d90555`)

### Refactoring
- **web**: adopt canonical pebble-motion.css SSOT from pebble-kit (`6f8d17da`)

### Maintenance
- **motion**: sync canonical pebble-motion.css from pebble-kit (`400e60bc`)
- **web**: stabilize botColor benchmark in webPerfR2 with V8 warmup and median sampling (`85d8d096`)
- **harness**: annotate bounded SWR poll sleep with archcheck:allow (`82adee60`)
- bump version (`1876208d`)
- bump version (`1139c2eb`)
- bump version (`71b775cd`)

## [v0.2.272] - 2026-12-17

### Features
- **motion**: unify Pebble Motion System, 3-node Remote Desktop progress, and native Stage collapse (`f6412b23`)
- **project-sync**: wire BackupPeers failover priority and ShadowWIP untracked capture across hub and node (`58b752e5`)
- **node**: add fast WIP change detection and workspace sync diagnostics (`d95620db`)
- **hub**: add cross-device handoff flush, auto-align latest ref, and multi-peer failover (`501b3929`)
- **project**: support untracked shadow WIP capture and latest branch ref resolution (`15d23299`)
- **quota**: add per-harness quota querying and Settings Quota tab (`bddcf7c9`)
- **config**: add cross-machine routine portability and proactive device-pinning rules (`b0492d48`)

### Bug Fixes
- **quota**: discover nvm/node CLIs, inherit macOS proxy, and hide unsupported engines (`fdb6c430`)
- **apple**: balance iOS grouped form row padding and model field spacing (`0e41687b`)
- **desktop**: prevent silent 78% mesh hangs and add connect_stage + traceId telemetry (`3fa46bd5`)
- **apple**: resolve 78% RD first-frame stall, add connect trace logs & diagnostic progress UI (`c2dfcc4c`)
- **cachewindow,hub,state**: align passive short-idle miss floor and missed cold stats (`f477f0f5`)
- **android**: remove unsupported idleNodeColor argument from PebbleConnectProgress call (`441c4fd8`)
- **apple**: remove nested box-in-box styling in grouped settings and forms (`e1def75b`)
- **project-sync**: resolve findProjectConfig call, normalize BackupPeers on update, and propagate ShadowWIPUntracked to remote nodes (`9d4070aa`)
- **ci**: build web dist in verify-web-layout, isolate absent favicon test, and annotate intentional test sleeps (`9dec74fd`)
- **quota**: remove unofficial OAuth polling and harden official CLI quota probes (`f8dd9cf8`)
- **mesh,hub,scheduler,push**: harden multi-node dedup, sub-bot outbound gates, and prompts (`768f95cb`)
- **scheduler,mesh**: add standby takeover grace window and in-flight slot claim to prevent multi-node duplicate routine runs (`a79c360c`)
- **scheduler,hub**: block non-routine sub-bot send_message on HTTP/CLI and suppress duplicate routine delivery (`65b35c3f`)
- **ci**: register PebbleDiagnosticsLogger in nativecheck shell list and use host GOOS platform in cluster status perf tests (`b1a7597f`)
- **web**: harden Windows/Web font-metric layout, add CDP layout audit, and update rules (`10571156`)

### Performance
- **apple**: eliminate 20Hz streaming redraws, protect Markdown caches, and zero-alloc RFC3339 parsing (`b69a9a2f`)
- **android**: optimize cold-start I/O, SSE coalescing, inline markdown/math, and Compose recompositions (`a5939ad2`)
- **web**: optimize markdown streaming, virtual list refs, SSE batching, and desktop frames (`1b84bc45`)
- **api**: add SWR+singleflight caching and parallel trace fanout for client Go APIs (`79e2f21f`)
- **mesh**: sync pebble-kit enterprise network optimizations (GRO-proof UDP relay frag, Happy Eyeballs, WSS batch-v1, DPI auto-steer) (`2382608f`)
- **mesh**: sync pebble-kit enterprise network optimizations (GRO-proof UDP relay frag, Happy Eyeballs, WSS batch-v1, DPI auto-steer) (`40d7d38b`)
- **mesh**: 100x multi-node failover race, health probe, and no-clear hints (`12f82cf6`)
- **desktop,channel,apple,web**: millisecond permission preflight, non-blocking startup, and desktop v2 fast-path (`59d499b7`)

### Refactoring
- **prompts**: remove over-defensive negative instructions across tools and system prompts (`370f14f3`)

### Maintenance
- **sync**: fix post-merge icon, i18n, CSS token, and sleep baseline sync (`f7077bc0`)
- **ci,icons**: enforce CI static/icon/layout/android gates, sync icons, align StageKind icons, and add arch/i18n guards (`2dc6def2`)

## [v0.2.258] - 2026-12-17

### Features
- **mesh**: detect same-machine Pebble Remote Desktop mesh for one-click join (`5f85f712`)
- **compaction**: cross-harness reversible compaction with 100x hot-path optimization (`5c1ebc90`)
- **desktop**: add speedtest debug endpoint and end-to-end remote desktop perf telemetry (`0efd243f`)
- **mesh**: implement Windows mDNS multicast socket primitives and exclude Clash meta TUN (`d2868c0c`)
- **vault**: add ssh-config sync and in-memory env run/export CLI (`8b7c2dc2`)
- **desktop**: add Windows frameless native chrome and embedded .syso icon resources (`ee060f2b`)
- **ui**: upgrade host pairing approval modal, owner-auth errors, and client pending-SAS UX (`596b72ae`)

### Bug Fixes
- **ci**: sync i18n, CSS token, Node 22 test flag, MCP docs, and Linux stat (`8da43968`)
- **build**: satisfy test_build_cache invariants (2GiB CAS, ZGC+ZUncommit 4G heap, extractable tunnel compute_hash) (`5f812778`)
- **apple-release**: pass bytes to COMPILATION_CACHE_LIMIT_SIZE in archive-ios.sh (`b1408a7c`)
- **terminal**: support copy/paste and fix Stage Terminal tab UX across Apple, Web, and Android (`7267bc7f`)
- **icons,update**: add macOS squircle + Android adaptive foreground/monochrome, fix Mesh peer auto-follow & stale manifest fallback (`6645a6b4`)
- **mesh**: prevent self-discovery on LAN across Go, Apple, and Android (`81b5a429`)
- **ci**: resolve Auto Release asset name collision and merge-parent tag check (`47c5a603`)
- **desktop**: detect native Linux X11/Wayland sockets when DISPLAY is unset on boot (`c3b11649`)
- **windows**: detect WebView2 shell and send wails:runtime:ready for caption controls (`5f4268f0`)
- **chat**: suppress intermediate trace notifications and bubbles across all clients (`e3c486e7`)
- **mesh**: sync Bonjour dedup from pebble-kit@5286ef5 (`33a70e61`)

### Performance
- **apple**: eliminate cold-start and managed-local connect bottlenecks (`ec37d072`)
- **sync**: 100x hotpath optimization for manifest, file, portable, and vault sync (`a44d565e`)
- **projects,hub**: cache mirror digests with singleflight/ETag and parallelize+cache changedFiles (`7ed91a31`)
- **cluster**: lock-free SWR snapshot and pre-encoded JSON cache for /api/cluster/status (`ce283f9d`)
- **storage**: 4-track log & chat storage optimization (async diaglog, O(1) history index, hardlink blobs, client cache dedup) (`2aeb2adb`)
- **mesh**: sync pebble-kit 1-alloc/4-alloc LAN discovery and IPv4-first dedup (`70aa4971`)
- **desktop**: eliminate remote desktop close stall and make all desktop controls 0ms instant across Apple, Android, and Web (`bc827a3b`)
- **apple-build**: fix 2KB CAS limit bug, add fast stat-fingerprint warm no-op, preserve worktree intermediates, and optimize signing (`73ee697a`)
- **web**: cache React Compiler transforms, scope Babel, and speed up build/test (`8dbc7814`)
- **build**: add L1 stat fastpath, parallel cache hashing, APFS clone bootstrap, and Go build parallelism (`b97e23ea`)
- **lan**: filter remote-desktop mDNS, harden cross-client dedup, and optimize parser (`50f8bcd2`)
- **rust,ci**: optimize Rust build profiles and CI/Release caching & parallelism (`827b1461`)
- **chat**: optimize all in-chat interactive cards, approvals, questions, secrets, and stage updates (`43bb5e2f`)
- **vault,memory,state**: 100x+ hot-path optimization and clean code trimming (`3c40f838`)
- **mesh**: lock-free peer trust & token auth snapshots, long-poll approval, coalesced config persistence, and sharded rate limiter (`ea0ce0f2`)

### Documentation
- **site**: align branding to Private Mesh Multi-Agent Orchestrator (`206674fc`)

### Maintenance
- **android**: optimize Gradle, Kotlin daemon GC, shared build cache, and fast-stat warm paths (`a349bffa`)
- remove stray local bot-hub-desktop binary (`9a473c5a`)
- **vault**: harden ssh-agent, env export, pqc v3, and path checks (`900ced5c`)
- bump version to 0.2.254 (build 256) (`47545d1d`)
- bump version to 0.2.253 (build 255) (`21c49c7d`)
- bump version after vault ssh-config sync and env CLI (`8663145b`)
- **release**: switch Apple release runners from macos-26 to xcode-27 (`b6a9295b`)
- bump version to 0.2.251 (build 253) (`75ca1a8f`)
- **mesh**: enforce paired-peer allowlist, per-device tokens, and host OS owner auth (`f6ef1618`)

## [v0.2.249] - 2026-12-17

### Features
- **discovery,mesh**: fix macOS LAN mDNS, loopback HTTP advertisement, and /api/info + /api/mesh/peers compat (`ea07b8bb`)
- **secrets**: return real-time vault toggle and save status to bots (`779ae37e`)
- **avatar**: redesign working-state motion as living soft-stone across web, apple, and android (`c46f4a44`)
- **mesh**: add Leave Network across backend, Web, Apple, and Android (`073c0025`)
- **vault**: upgrade Pebble into primary vault with Passkey, full OTP, multi-source dedup merge, Bot MCP/CLI, MV3 extension, Apple CXP/AutoFill, and multi-client UI (`5439ac47`)
- **seo**: optimize technical SEO, bilingual /zh/ route, GEO llms.txt, CWV, and docs cross-links (`0726cb03`)
- **web**: make fullscreen remote desktop toolbar responsive on mobile (`c02d3bca`)
- **desktop**: bidirectional fallback to local pebble-remote-desktop with hop guard (`c2c02d87`)
- **bot-info**: split routines & memory tabs and surface latest routine status (`887b7bc1`)
- **mobile**: unify compact BotInfo as section list -> native push detail across iOS and Android (`fab33037`)
- **desktop**: peer proxy parity, view-only, smart Cmd/Ctrl remap, type_text, release_all, refresh_stream, telemetry HUD, and mobile key bar (`ce82082a`)
- **desktop**: complete all 12 advanced remote desktop interactions across backend, Web, Apple, and Android (`9a77ab33`)

### Bug Fixes
- **native**: sanitize LAN hostnames, fix QR scan layout shift, and speed up mesh discovery (`40afaf1c`)
- **desktop**: guard cold snapshot writes with stream generation and relax flaky test timers (`4ca8bd2e`)
- **apple**: split SSEEventDecoder.decode into @inline(never) frames to prevent iOS Debug worker thread stack overflow (`c70e6b6b`)
- **mesh-sync**: complete portable config LWW sync, hub CRUD ordering, and hot-apply SSE (`566957e0`)
- **ios**: restore native top 5-tab strip with iOS 26 Liquid Glass pill in compact BotInfoSheet (`0cb2d973`)
- **clients**: align SSE sync listeners, memory status refresh, and field-level settings patches (`de5a8675`)
- **apple**: native iOS BotInfoSheet hierarchy, swipe-back transitions, and edge-semantic chat scroll (`c472e914`)
- **ios**: preserve botInfoReturnTarget when popping to BotInfo in compactPath (`a1ecba08`)
- **hub,state**: harden cold-start telemetry, reattach metadata, and pre-expiry warm timers (`1876501d`)
- **cachewindow,harness**: harden implicit TTL noise filter and warm pool stability (`7a458ab6`)
- **harness,ci**: wait for exitDetail on early Claude stdin EPIPE and use clobbering release asset uploads (`fcca9059`)
- **apple**: isolate NavigationStack per detail mode to prevent blank chat after returning from BotInfo or Settings (`c98c3d3b`)
- **hub,config,cli**: harden pre-expiry warm compact, cache TTL clearing, and settings surface (`01e677fb`)
- **clients**: preserve bot sessionContext fields, sync Android autoRotate draft, and unify context settings UI (`c400880a`)
- **cachewindow,harness**: harden provider detection, priors, and TTL resolution (`fd08ac13`)

### Performance
- **mesh**: optimize leave-network teardown and idempotent fast-path (`96a2ad2a`)
- **desktop**: lock-free permission cache, pooled fallback proxy, and raw JPEG SWR frame cache (`7366e57d`)
- **mesh-sync**: leading-edge 0ms dispatch, async coalesced config persist, settings-only delta, and deterministic LWW tie-breaker (`532e7dfb`)

### Refactoring
- **vault**: add vaultSave policy enum, nested vault status, and 100x+ vault hot-path optimizations (`6ccb1e5b`)
- **stage**: adopt shared PebbleStageChromeLayout across Apple and Android fullscreen desktop (`83b270e6`)
- **desktop**: native fullscreen top bar and responsive compact bottom pill on iOS and Android (`fa7970bc`)

### Documentation
- **rules**: reference shared Pebble ecosystem baseline in pebble-kit (`753710fd`)

### Maintenance
- bump version to 0.2.249 (build 251) (`9e31033c`)
- **avatar**: sync canonical PebbleCore from pebble-kit (`d9826e53`)
- bump version to 0.2.244 (build 246) (`e2c61bbb`)
- bump version for fullscreen remote desktop native refactor (`179ef4fd`)
- bump version to 0.2.242 (build 244) (`2a788e4b`)
- **channel**: seed bootstrap sub-handler cache in tests to fix cold settings flake (`a4c0fd61`)
- bump version to 0.2.241 (build 243) (`a43738e7`)
- docs,android: codify cross-platform isomorphism rules and align Android botInfoReturnTarget (`71dd1eab`)
- bump version to 0.2.240 (build 242) (`55567a0c`)
- bump version (`97cb5c20`)
- bump version (`971026fa`)
- bump version (`a871f0a5`)
- **hub**: align probe provider expectation with hostname normalization (`c074f54f`)
- bump version (`65946f94`)
- bump version to 0.2.235 (build 237, tag v0.2.235) (`4a5e9015`)

## [v0.2.234] - 2026-12-16

### Features
- **harness**: add built-in 2026-12 model pricing fallback for missing CLI cost (`bda5fefc`)
- **cache**: default auto-rotate off while keeping pre-expiry warm compact on for deterministic-TTL Claude targets (`3af42953`)
- **desktop**: fix click-and-drag and complete full remote desktop interactions across Go, Web, Apple, and Android (`f834d689`)
- **ui**: add distinct working-state avatar animations and sub-bot indicators across chat list (`3160c1c1`)
- **ui**: surface pre-expiry warm compaction settings and cold-cache reasons across Web, Apple, and Android (`c64afc54`)
- **hub**: add pre-expiry warm toggle, cache diaglog events, and rust model parity (`d6865996`)
- **hub**: add proactive pre-expiry warm compaction for deterministic-TTL harnesses (`7f001c08`)
- **chat**: add 2-option next-step split decision cards across backend, web, apple, and android (`e18090e2`)

### Bug Fixes
- **apple**: restore BotInfoSheet Liquid Glass scroll-under and simplify BotInfoSidebarView (`a43d6a5d`)
- **macos**: prevent recursive layout stack overflow in permission drag guide panel (`c199beaa`)
- **mesh**: keep offline devices visible and order-stable across online state changes (`176f92da`)
- **build**: re-sign Debug dylibs inside Pebble.app before bundle codesign (`4aad8ef6`)
- **test**: force native desktop mode in busy-hint test and align routine OnPermission expectation (`5a09f538`)
- **apple**: render NextStepCardView as rounded cards matching web and android (`3d9c7a22`)
- **macos**: fix floating permission drag guide visibility, Stage Manager docking, and all entry triggers (`3d90acfe`)
- **sync**: break infinite oversized-file sync retry loop (`f7be2675`)
- **android,ci**: pass connectStartedAtMs to finishConnectedProfile and keep iOS TestFlight upload non-blocking (`d7f26264`)
- **cache**: classify cross-host/implicit misses, filter task receipts, sync cold_reason (`5fd132df`)

### Performance
- **macos**: accelerate permission probing, event detection, and guide panel sizing >100x (`d32d7519`)
- **macos**: harden permission guide panel focus lifecycle, off-main-thread docking, and daemon reload batching (`8598c14f`)
- **apple**: wire ETag/304 Not Modified on /api/bootstrap resume and /api/projects refresh (`2ff96bda`)
- **update**: accelerate full-chain self-update pipeline up to 212x and fix macOS codesign verification (`28413433`)
- **cellular**: add sync manifest ETag/304 + peer cache, compact bot lastMessage previews, and Android projects ETag (`3287b673`)
- **cellular**: compact bootstrap terminal tasks, add ETag/304, manifest micro-cache, and Android connect perf telemetry (`bf0a311f`)
- **diaglog,harness,hub**: add full-stack turn/cache/harness observability and internal cache stats (`c1e229e9`)
- **project,hub**: add SWR dirty probe cache, parallel workspace snapshot, and fingerprinted mirror inspect cache (`64167133`)
- **update**: persist self-bundle metadata sidecar and pool SHA-256 copy buffer (`a6e2601f`)
- **coldstart**: non-blocking cold auth probes and faster macOS daemon boot (`9b70757a`)
- **sync**: skip precompressed media gzip, stream GET /api/sync/file, eliminate double SHA256 and WalkDir cache scans (`aae93151`)
- **agy**: decouple ModelOptionDescriptors from Models subprocess lock and log slow /api/settings breakdown (`f36e9329`)
- eliminate /api/settings cold latency bottlenecks and fix Apple cold-start timing (`5ae9062d`)

### Maintenance
- bump version to 0.2.234 (`7a93a732`)
- bump version to (`720429fb`)
- bump version to 0.2.232 (`0ac1b5bb`)
- untrack prebuilt local mobile jniLibs binaries (`05647c95`)
- bump version (`ff997c8c`)
- bump version (`d863cad9`)
- bump version to 0.2.229 (`c766b447`)
- bump version (`5fe41bae`)
- bump version to 0.2.227 (`11951a11`)
- bump version (`0b5befb5`)
- bump version (`dc23313c`)
- bump version (`b6f91095`)
- bump version to 0.2.222 after perf-diag-observability swarm (`4746544c`)
- bump version after floating permission guide fix (`9b379b76`)
- bump version to 0.2.220 after Round 2 perf swarm (sync loop, cluster/projects, self-bundle) (`f24b8179`)
- bump version to 0.2.219 after sync & cold-start perf swarm (`19a33a0c`)
- bump version to 0.2.218 after AgyHarness lock fix (`38159834`)
- bump version after /api/settings perf and Apple cold-start fixes (`0fdb6e41`)
- bump version to 0.2.216 for next-step split decision cards (`022f41fd`)

## [v0.2.215] - 2026-12-16

### Features
- **hub,state,channel**: persist sticky bot execution host affinity with 3h TTL and deviceOrder fallback (`c56860ac`)
- **desktop**: unlock cellular 4K60 ultra preset with XOR FEC, micro-pacing, and peer mesh QoS feedback (`f34301d9`)
- **diag,hub,mesh,apple,android**: add category=perf telemetry for cold start, connect, first frame, turn stages, and slow API/Mesh RPC (`e3e87c4f`)
- **site**: enable staged scroll and dual-row carousel autoplay on mobile (`064d4ca9`)
- **macos**: add floating drag-to-grant permission panel and signature-change TCC reset (`3ea960f4`)
- **apple**: add elastic spring Stage sidebar split and restrained bubble reflow motion (`b554c329`)
- **release**: add dual-track iOS IPA and conditional TestFlight release (`9a0e1694`)
- **ui**: refactor bot settings into sidebar layout with bidirectional settings jump (`65e6f3bd`)
- **composer**: fall back to harness logo when model label cannot fit (`ec7dbc08`)
- **site**: tighten OG cover to 1008x630 (16:10) and bust preview cache (`682996bf`)

### Bug Fixes
- **apple**: pass connectStartedAt into finishConnectedProfile for hub_connect_perf (`65aecfdd`)
- **apple**: use H264StreamMeta.preset in video_first_frame perf diaglog (`c27b482e`)
- **apple**: use single NavigationStack root in NavigationSplitView detail for native macOS 26 Liquid Glass scroll edge (`7ecc063f`)
- **hub,state**: keep 0% cacheHitRate on cold fresh starts for footer display and detect stale cross-host bindings (`7ef32290`)
- **apple**: mount BotInfoSheet and SettingsView in sibling NavigationStacks for native Liquid Glass (`ac1bb609`)
- **apple**: hide underlying ChatView and its toolbar while BotInfoSheet overlay is active (`5d16d495`)
- **apple**: remove live-resize layout freeze so chat text stays visible and reflows live during sidebar drag (`cd315790`)
- **apple**: render BotInfoSidebarView inside BotInfoSheet page instead of replacing outer sidebar (`39ae0b33`)
- **apple,desktop**: keep iOS desktop alive across transient overlays, add background grace keepalive & fast-probe resume (`77da759d`)
- **release**: always pass -allowProvisioningUpdates in archive-ios.sh (`b43a452a`)
- **apple**: smooth Stage sidebar drag resize and match collapsed toolbar chrome (`8fe1d265`)
- **diag,apple,android,web,mesh**: fix client auto-flush self-cancellation, wire Hub.LogDiag, add mesh-wide clear and dedupe (`2364b130`)
- **test**: filter peerRequests path in desktop_peer_test and guard Unix-only rust_bridge_test on Windows (`9ccc6001`)
- **site**: guard localStorage access and fix GitHub Pages footer links (`5fef2f61`)
- enforce user-decided escalation and eliminate silent refusals across prompts, browser, approvals, secrets, and harnesses (`890e6f86`)
- **browser**: harden isolation, add install/doctor, and scope hub lifecycle teardown (`1a0c8b9b`)
- **browser**: isolate macOS headless Chrome, reap idle orphans, and fix --help URL launch (`15679d69`)

### Performance
- **pairing**: pipeline QUIC PQC, inline join bootstrap, and cache slow bootstrap sub-handlers (`4f238e65`)
- **pairing**: instant QR pairing feedback and parallel cellular fast-path (`00ed30ca`)
- **macos**: keep single persistent NavigationSplitView/NavigationStack for settings and optimize page transitions (`c43e33e5`)

### Documentation
- **site,readme**: focus positioning on cross-harness collaboration (`65b8246e`)
- **site**: align security heading copy with private mesh positioning (`6a7dde8b`)

### Maintenance
- bump version to 0.2.212 (`e1e3bef1`)
- untrack local apps/mobile build artifacts (`112be80a`)
- bump version after cold cache display and cross-host binding fix (`3b1f6202`)
- bump version to 0.2.210 (`ea145c73`)
- bump version after removing live-resize freeze (`a4564b7b`)
- **release**: keep -allowProvisioningUpdates enabled by default in archive-ios.sh (`ba956bf0`)
- untrack local apps/mobile build artifacts (`482c6c5e`)
- bump version for Stage sidebar drag and toolbar fix (`7ff7d3f0`)
- **release**: automate iOS TestFlight archive and upload on release (`8b1ca059`)
- skip CI jobs for release-pr/* pull requests (`98a79dad`)

## [v0.2.198] - 2026-12-16

### Features
- **site**: refresh OG preview with Pebble flock and Private Mesh copy (`ea077a40`)
- **site**: optimize mobile layout, nav drawer, and Live UI demo (`12c39169`)
- **site**: add social preview OG image and refine blue Cobalt bot shape (`319a6020`)
- **ui**: use full-window depth sheet motion for widescreen settings (`91428ec8`)
- **diag,apple,android,web,mesh**: add cross-platform crash capture, disk persistence, Mesh diaglog aggregation, and fix iOS sub-bot task transition crash (`3de8835d`)
- **live-turn**: implement Plan B linear timeline streaming across Hub, Web, Apple, and Android (`8848ba9e`)
- **rust**: add pebble-core, pebble-desktop, pebble-mesh, and pebble-vault workspace (`c2913cce`)
- **hub,state,harness,runnerd**: harden orchestration session cache with atomic turn commit, persistent bot tokens, host-authoritative sync, and structured cold-reason telemetry (`cdb9455b`)
- **release,cli**: add Windows desktop release pipeline and pebble open app launcher (`85b1b91a`)
- **ui**: collapse all harnesses by default in multi-harness model picker across Apple, Android, and Web (`10553f9b`)
- **mobile**: restore wide-phone landscape split view while keeping desktop auto-fullscreen (`0875514a`)

### Bug Fixes
- **ios**: disable Swift prefix mapping on AppIntents targets for Xcode 26.6 (`74d97283`)
- **macos**: prevent duplicate main windows on Dock reopen (`f4e040b2`)
- **tasks**: route subagent cards/results directly to user and sync stage status (`53c2244a`)
- **chat**: scroll to top of newly synced unread messages on bot entry (`3a02206d`)
- **live-turn**: collapse historical process steps by default across Apple, Android, and Web (`80e33541`)
- **desktop,mesh**: eliminate false target_offline and optimize LAN remote desktop throughput (`9ca7bcc0`)
- **rust**: harden PQ KEX, IPC auth, HTTP pooling, FFI handles, and vault interop (`6e5ed032`)
- **vault**: reject stripped PQC signatures and verify plain archive SHA-512 (`3aed4793`)
- **rust**: remediate security, FFI, PQ handshake, and bridge audit findings (`22e6e15e`)
- **chat**: exclude history-synced messages from jump-to-latest badge count (`5d3935a9`)
- **hub**: guard split_git_sync snapshot dir with acquireInFlightManagedDir against worktree GC (`347491d1`)
- **hub,harness**: skip zero cacheHitRate on cold fresh runtime and preserve ACP composite model when available is empty (`0e62958b`)
- **apple**: flatten ModelPickerSheet LazyVStack into single ForEach to prevent cross-harness row corruption (`16aee73f`)
- **durable,hub**: always rollback uncommitted sqlite tx on ctx cancel and serialize default-port mesh persistence test (`19e1787e`)
- **apple**: use unified native NavigationStack on compact iOS for native push and swipe-back (`5e00b64b`)
- **ui**: restore Settings, Stage, and drawer animations across Apple and Android while keeping perf optimizations (`5c996ad3`)

### Performance
- **web**: offload desktop decode to worker, add bidirectional chat virtualization, enable React Compiler (`f4f3eab7`)
- **desktop**: 100x faster first-screen open via cold snapshot replay, zero-copy SCK seed, and client prewarm (`d338e6ee`)
- virtualize unified Android model picker, stabilize Apple/Web row diffing, and defer Android Stage teardown (`889bf516`)

### Refactoring
- **ui**: unify repeated chat, composer, banner, and stage surfaces across Apple and Android (`88a93c63`)
- **apple**: modularize native glass split-column surfaces and unify repeated UI Chrome (`8f1fc6de`)

### Documentation
- add SECURITY.md and structured GitHub issue templates (`4bba2ee1`)
- link live GitHub Pages site and add gemini-desktop-swarm cross-link (`18a40e11`)
- redesign bilingual README and site showcase with Pebble bots and Apple device mockups (`51280479`)

### Maintenance
- **macos**: prefer Developer ID Application certificate over Apple Development (`33db8bfc`)
- implement 5 P0 red-blue hardening fixes across vault, desktopd, and FFI (`8c95b79d`)
- untrack stray apps/mobile jniLibs binaries (`b5681e0f`)
- **apple,android,web**: soften startup connecting and loading states to avoid layout jumps (`b8cbe613`)
- update self-hosted runner repository condition to jarvisluk/Pebble-Bot (`f3c22e4b`)
- rebrand repository to Pebble-Bot and add full site SEO (`94561ef0`)
- **release**: sync remaining version files for 0.2.191 (`5a6f8408`)
- bump version to 0.2.185 (build 187) (`fd48cfbc`)
- untrack legacy apps/mobile tunnel binaries (`cadd1a2a`)

## [v0.2.178] - 2026-12-15

### Features
- **ui**: unify harness+model picker and refactor bot secondary info page vs right sidebar (`c1c417df`)
- add server-driven harness model options passthrough and per-harness auto-rotate toggle (`4ac13c08`)
- **projects**: push-on-commit fan-out across Mesh peers and default node clean_current fast-forward (`e8d8a22b`)
- **context**: default auto-compact passthrough, 400K window, and cache-expiry rotation (`d2adc803`)
- **mesh**: race all mesh cluster nodes in parallel and upgrade underlay links (`6dea9028`)
- **runtime,scheduler**: add portable runtime auto-bootstrap, capability-aware failover, and Mesh workload leases (`cba454b2`)
- **vault**: add declarative envRefs injection and fix multi-peer mesh vault sync (`6e9eefaf`)

### Bug Fixes
- **apple**: sync macOS NSToolbarItem width and clip Stage tab bar overflow (`a78626a0`)
- **ui**: collapse & search intranet services list and fix dark-mode Toggle tint (`4e75f763`)
- **harness,sync,ui**: resolve cross-node model prefix, broadcast synced routine acks, and show unread counts (`72621f90`)
- **pi,apple**: complete Pi thinking/permission parity and fix model picker expand & lag (`1e441d87`)
- **apple**: decouple markdown sizing from text view state and size stage tabs explicitly (`052af933`)
- **harness**: expose Pi thinking levels and wire model thinking (`8fa5d966`)
- **apple**: hug message bubble width to content on macOS (`43aa727a`)
- **hub,runnerd**: isolate parallel mesh test ports and drain steer response before streamDone (`73758a5a`)
- **mesh**: preserve UDP destination IP and interface via PKTINFO for cellular IPv6 replies (`f14babc9`)
- **sync,apple**: recover failed history loads and bound bootstrap sub-handlers (`89df6782`)
- **steer**: checkpoint pre-steer tool calls and prevent premature read receipts (`8270eb55`)
- resolve Git 2.43 merge-tree, systemd-run fallback, and scheduler test race on acer runner (`1c4d1a52`)
- **apple**: use dedicated NavigationStack for compact Settings to prevent iOS hang (`3a0f70df`)
- **apple**: adapt collab popover to sheet on compact iOS (`aaae22e2`)
- **hub**: pause turn timeout before publishing pending secret request (`fa6fc3d0`)
- **channel**: eliminate active/passive mesh replay race and align WAN auto profile test (`fad0fa09`)
- **desktop**: report downstream proxy write stalls as upstream QoS backpressure (`780a1329`)
- **desktop**: prevent multi-hop proxy floor crash and unblock HEVC preset recovery (`e4955745`)

### Performance
- **desktop**: cut LAN and WAN remote desktop first-connection latency (`9829c0de`)
- 100x+ speedup for Stage return animations and model menu switching (`9bada213`)
- **mobile**: eliminate cold-open and resume server connection stalls (`62bbe861`)
- **clients**: adopt single-RTT bootstrap, incremental message delta, and OkHttp concurrency tuning (`ff1ccfb0`)
- **sync**: speed up WAN sync via direct IPv6 Mesh upgrade, h2c, compression, bootstrap, and delta messages (`cf91ab58`)

### Maintenance
- require user approval for all cross-bot mutations (`b4a1e387`)
- harden publish_cache, add job/test timeouts, expand path filters, and document anti-flaky rules (`34fe9933`)
- **hub**: widen WaitIdle quiet window in TestHubWaitIdleAcceptsTrafficAndResetsQuietTimer (`639b6223`)
- use runner.environment != 'self-hosted' for setup-go cache (`644f90fe`)
- skip remote setup-go cache on acer self-hosted runner (`035036be`)
- bump version to 0.2.159 (build 161) (`264f1380`)
- route main race jobs to acer runner, split python tests, and cache cross builds (`f8fd7129`)
- bump version to 0.2.158 (build 160) (`48cf159c`)
- bump version to 0.2.157 (build 159) (`28550296`)
- bump version to 0.2.156 (build 158) (`0ab9f6ad`)
- bump version to 0.2.155 (build 157) (`d4af7dd9`)

## [v0.2.154] - 2026-12-15

### Features
- **deploy**: wait for remote idle state before restarting pebble (`ec4829ad`)
- **channel**: route main bot turns to warm-cache peer across mesh nodes (`b7cc3a74`)
- **ui**: show output token speed (TPS) in assistant message footers (`61b1a303`)
- **chat**: refactor macOS continuous text selection and add structured message reply across Web, Apple, and Android (`4f7fc43b`)
- **ui**: widen mobile narrow chat bubbles to 94%/82% (`d2253da3`)
- **chat**: add structured message replyTo persistence, sync, and prompt context (`fab00dc7`)

### Bug Fixes
- **hub,scheduler**: protect routines from premature detach, runnerd leaks, and restart cancellation (`d587691b`)
- **desktop**: gate QoS ramp on real motion throughput and skip no-op preset upgrades (`cd9a6a1b`)
- **scheduler**: stabilize mesh leader election and add per-routine targetDevice pinning (`844772f8`)
- **desktop**: make portrait trackpad pointer isotropic and flush pending moves (`412c6ad4`)
- **deploy**: expand dotenv placeholders and host/port in idle check (`b61d238b`)
- **harness**: prevent orphan opencode daemon and wait for subprocess exit on close (`df6ab211`)
- **apple**: invert macOS remote scroll wheel direction and accumulate sub-pixel deltas (`33c65781`)
- **hub**: resolve upstream fetch, mirror proxy, local embed, and runnerd scope errors (`7dc08ff1`)
- **push,native**: preserve sub-bot Live Activity and send sub-bot completion/failure notifications (`bb2c7c22`)
- **apple**: remove stray semicolons before chained member calls across Swift views (`e81ca755`)
- **macos**: sync selectable markdown text before sizeThatFits measurement (`367c2479`)
- **sync**: sync live bot working status and task activity across nodes (`f179190b`)
- **state**: reconcile duplicate active sessions with cache-hit-first deterministic ordering (`546b9d80`)
- **hub**: prevent false cross-harness model/provider switches and ACP cache double-counting (`8026c371`)
- **harness**: preserve composite model ID across ACP config_option_update (`0e564364`)
- **apple**: draw wrapped inline code backgrounds per line fragment on macOS (`18101952`)
- **ci**: resolve headless Linux, web dist, Pillow, and race failures (`55691c13`)
- **macos**: use explicit TextKit 1 stack and optional CGSize? sizeThatFits for selectable chat bubbles (`86440e11`)
- **ui**: separate macOS collapsed Stage toolbar buttons and restore bot switcher dropdown chevron (`55dd0279`)
- **sync**: sub-second cross-node pin/message sync, SSE watchdog, and bot preview embedding (`caff9f91`)

### Performance
- **mesh**: persist stable UDP port and accelerate peer reconnect (`f08bcc28`)
- **desktop**: optimize WAN/5G streaming and fix idle-to-motion QoS stutter (`36ee095a`)
- **desktop**: stream mesh peer video over QUIC stream and unlock LAN 4K 60fps (`7ce22b48`)
- **sync**: dramatically accelerate cross-device sync across mesh, delta, files, vault, and mirrors (`ac9b801d`)

### Refactoring
- **slim,perf**: cut codebase LOC >50% and accelerate hot paths up to 368x (`4d646b09`)

### Maintenance
- bump version to 0.2.154 (build 156) (`e55f1add`)
- bump version to 0.2.153 (build 155) (`6d37c2bc`)
- bump version to 0.2.152 (build 154) (`9fefc00a`)
- bump version to 0.2.151 (build 153) (`610b4ca8`)
- bump version to 0.2.150 (build 152) (`67a3e2a7`)
- bump version to 0.2.149 (`83a70792`)
- bump version to 0.2.148 (build 150) (`b0473e17`)
- bump version to 0.2.147 (build 149) (`e5feabb1`)
- bump version to 0.2.146 (build 148) (`84cdf2ac`)
- bump version to 0.2.145 (build 147) (`5eef2cf9`)
- bump version (`f4986c2e`)
- bump version to 0.2.142 (build 144) (`9b23560f`)
- bump version to 0.2.141 (build 143) (`c8dbfd5c`)
- bump version to 0.2.140 (build 142) (`ec2e0261`)
- bump version to 0.2.139 (build 141) (`ec5938f3`)
- bump version to 0.2.138 (build 140) (`9d89eedf`)
- bump version to 0.2.137 (build 139) (`424e726a`)
- bump version to 0.2.136 (build 138) (`916ced48`)
- **cli**: disable peer mesh in serve drain tests to avoid Windows CI flake (`7325236f`)
- bump version to 0.2.135 (build 137) (`4319b49b`)
- bump version to 0.2.133 (build 135) (`6b92bac9`)
- bump version to 0.2.132 (build 134) (`0845c0c2`)
- bump version to (`a0256a7c`)
- bump version to 0.2.130 (build 132) (`76696cdd`)
- bump version to 0.2.129 (build 131) (`e7abb084`)

## [v0.2.128] - 2026-12-15

### Features
- **avatar**: port shared pebble core to native apps and add live-turn work moods (`6f000b6f`)
- **avatar**: generate pebble avatars from a shared core with shuffle picks (`d95443f3`)
- **routines**: error ack watermark, direct trace links, mesh trace proxy, and failure auto-triage (`f14313c5`)
- **harness**: harden all subprocess lifecycles, read-only MCP approvals, and ACP v2 dual-stack support (`58c806e4`)
- **intranet**: add cross-device intranet browser tabs and local port forwarding (`b5b28ffb`)
- **site**: point iOS download CTA to TestFlight beta (`72114aee`)
- **desktop**: add native Linux/Windows GUI backends and remove agent-desktop (`b316ec46`)
- **desktop**: native macOS AX GUI automation engine and direct switchover from agent-desktop (`ba3c39a9`)
- **browser**: pure-Go native CDP browser automation and direct switchover from agent-browser (`af385d3c`)
- **terminal**: support selecting target machine in stage terminal tab (`1479e6bc`)
- **desktop**: add Windows virtual display borrow/return and Linux empty-slot auto-reap (`a977999d`)
- **desktop**: auto-destroy ephemeral macOS virtual displays on borrow return (`a07d4543`)
- **vault**: implement post-quantum credential vault across Go, CLI/MCP, Web, Apple, and Android (`3afe6042`)
- **desktop**: add macOS CGVirtualDisplay virtual slots, window borrow/return, and unified computer-use architecture (`e559fe10`)

### Bug Fixes
- **apple**: keep collapsed wide Stage tabs inline in toolbar to remove empty top gap (`972a6e1c`)
- clarify bot IM replies and refine Markdown typography (`215a95c1`)
- **harness**: skip sandboxed agy auto mode when skip-permissions is active (`e426e84d`)
- **ui**: restore custom Stage tabs, split sidebar toolbar buttons, and use avatar-only bot switcher (`1d660a83`)
- **cachewindow**: refine agy model priors and guard manual ttl uncertain zone (`3f294377`)
- **ui**: audit and polish selection boxes, pickers, contrast, truncation, and English plurals across all clients (`4e20b25e`)
- **sync**: sync bot pinned state across hub, clients, and cluster (`a31d5434`)
- **harness**: settle post-NO_REPLY ACP hangs and capture timeout forensics before cleanup (`2e483458`)
- **projects**: aggregate mesh peer project mounts and proxy mesh mirror sync (`02e84ef9`)
- **apple**: prevent duplicated Stage toolbar items on collapse, move sidebar toggle to sidebar, and align toolbar tabs to Liquid Glass capsules (`b190710a`)
- **apple**: prevent duplicate back buttons and fix project detail navigation in Settings (`41665756`)
- **hub**: fall back to routine_runs when looking up routine task and events (`14714a16`)
- **vault**: adopt native sub-tabs and clean grouped settings UI across Apple, Android, and Web (`ab84d450`)
- **runnerd**: flush in-flight steer responses before FrameDone and remove test sleeps (`effcef2e`)
- **scheduler**: surface remaining silent routine/dream/webhook errors and fix CI flakes (`8f694117`)
- **ci**: enable purego auto-fallback for Linux make vet/test, expand race coverage, and upgrade workflow actions (`45f8722f`)
- **cache**: repair and ignore unmeasured zero cache_hit_rate rows from legacy sync (`204234dc`)

### Maintenance
- bump version to 0.2.128 (build 130) (`9f2a7ce0`)
- bump version to (`b9f714c3`)
- bump version to 0.2.126 (build 128) (`f19d4a2a`)
- bump version to 0.2.125 (build 127) (`f20aa7c8`)
- bump version to 0.2.124 (build 126) (`e68b77b3`)
- bump version to 0.2.122 (build 124) (`dcb81e7e`)
- bump version to 0.2.121 (build 123) (`fdebb0f0`)
- bump version to 0.2.120 (build 122) (`6599ac93`)
- bump version to 0.2.119 (build 121) (`b75c9a69`)
- bump version to 0.2.118 (build 120) (`8102e03f`)
- bump version to (`3e5ac6e4`)
- bump version to 0.2.116 (build 118) (`92e1b657`)
- bump version to 0.2.115 (build 117) (`62a4dba8`)
- **build**: stop tracking internal/web/dist build artifacts (`9b258cca`)
- ignore worktrees directories and track Xcode Cloud manifest (`c59b445d`)
- bump version to 0.2.114 (build 116) (`2af8822e`)
- run Python script tests in verify-go-core where bin/pebble is built (`361d0d1c`)
- parallelize verify jobs, deduplicate race runs, and reuse prebuilt pebble binary in tests (`2ee3fbc6`)
- bump version to 0.2.113 (`2719ca16`)
- **apple**: set ITSAppUsesNonExemptEncryption to false for automated TestFlight uploads (`18668055`)
- bump version to 0.2.111 (build 113) (`b61092c5`)
- **apple**: add Xcode Cloud ci_post_clone script for Go tunnel and signing (`9c395c1d`)

## [v0.2.109] - 2026-12-14

### Features
- **site**: keep carousel gliding on hover and pause with cooldown only on scroll (`deccdb88`)
- **site**: upgrade demo models to latest capitalized names with provider logos (`aab58c28`)
- **mesh**: upgrade multi-device pairing with zero-click QR, live countdown, channels, SSE feedback, and fast failover (`8db6e3f4`)
- **site**: add radial confetti ribbon burst on hero intro and keep Ripple untranslated (`2f62b972`)
- **permissions**: 100x first-run authorization & live TCC detection (`5825955b`)
- **site**: cluster hero BOTs into cozy layered huddle and add subtle ceramic micro-accents (`ea1b0f0c`)
- **site**: make hero BOTs larger with varied sizes, tight playful huddle, and land before text reveal (`e8c4d797`)
- **site**: add black-screen centered enlarged BOT intro with gradual headline reveal (`e706479c`)
- **site**: choreograph hero BOT lineup-and-hop parade and make staged scroll more responsive (`217feddc`)
- **harness**: complete passthrough and pooling across non-ACP harnesses (`c667c0bc`)
- **site**: add interactive Pebble landing page, realistic remote desktop, and dual-row features marquee (`ab677538`)
- **desktop**: 100x remote desktop clipboard and shortcut upgrades (`32cd13aa`)
- **acp**: complete ACP protocol passthrough across all ACP harnesses (`e2bfd9a3`)

### Bug Fixes
- **scheduler**: fail fast and report errors on missing watch scripts (`ab72c0be`)
- **pages**: split build/deploy jobs and upgrade Pages actions to Node 24 versions (`101807ee`)
- **site**: raise hero BOT z-index above copy box and replay intro on reload (`b75ae634`)
- **site**: ignore vertical scroll jitter in carousel cooldown trigger (`e7675162`)
- **site**: restore BOT click confetti burst on all pages and switch demo to Gemini (`cd9ed424`)
- **runnerd**: resolve runner-daemon project root and state dir independent of CWD (`bb6a4ba3`)
- **network**: unify pairing to single mesh invite QR and ensure Tailcat fallback (`eb89c034`)
- **site**: prevent fast upward momentum scroll from stranding between opening stages (`0abb9e91`)
- **desktop**: sync bidirectional clipboard and fix remote desktop shortcuts across hosts and clients (`71b1d8e0`)
- **harness**: preserve cache telemetry across sync and stop ReadOnlyPaths pool thrashing (`8a4322a8`)

### Performance
- **stage,chat**: eliminate Stage-to-Home stalls and speed up navigation hot paths >100x (`1aac8700`)
- **backend**: 10x-60x hot-path optimizations for memory search, history FTS, workspace paths, and SSE fanout (`27b39460`)
- **backend**: optimize memory FTS, workspace path resolution, mesh packet pooling, and eventlog streaming (`66a0324d`)
- cache session turn vectors in memory and remove streaming hot-path sorts/parses (`4edd011f`)
- **cache**: harden harness model matching and end-to-end cache telemetry sync (`d65bed09`)
- incremental streaming markdown cache and batched SQLite/JSON hot paths (`25321d8a`)
- **fullstack**: fix placement cache eviction, pool gzip writer, split web chunks, and optimize Android state map (`4e5ff8f8`)

### Refactoring
- **site**: reuse official harness SVG icons from web/src/assets/harnesses (`baed8355`)
- **site**: modularize landing & demo scripts and add UI micro-animations (`6f804622`)

### Maintenance
- **site**: vary section BOT placements playfully across card edges and corners (`72533427`)
- **site**: add interactive section BOTs and flatten nested card boxes (`4d2b1331`)
- bump version to 0.2.106 (build 108) (`855a3b85`)
- bump version to 0.2.105 (build 107) (`f63daf66`)
- bump version to 0.2.104 (build 106) (`d5fc6ba2`)
- **site**: unify ceramic-glaze bar motifs across hero, section headers, and cards (`2c061727`)
- sync version.json to 0.2.103 (build 105) (`f9d4da7a`)
- bump version to 0.2.103 (build 105) (`59f4fa56`)

## [v0.2.101] - 2026-12-14

### Bug Fixes
- **apple**: break up StageDesktopCanvas modifier chain for Xcode 26 Release (`d6b245ef`)

### Maintenance
- **release**: raise default auto-release threshold from 10 to 30 (`c51107b6`)

## [v0.2.100] - 2026-12-14

### Features
- **tools**: enforce bot-first progressive tool guidance and unify long timeouts and node resolution (`fb9b42c3`)

### Bug Fixes
- **release**: avoid Android Kotlin daemon OOM in CI release packaging (`ca0a9946`)
- **release**: use macos-26 runner for Xcode 26 SDK (`f5531ba2`)

### Documentation
- **rules**: track GitHub CI and Auto Release when push hits auto-release threshold (`1976939e`)

## [v0.2.99] - 2026-12-14

### Bug Fixes
- **release**: fix Android SDK setup and macOS Release type-check failure (`40c1c1d5`)
- **macos**: parse host-daemon SSE byte-by-byte so blank delimiters are not dropped by AsyncBytes.lines (`ec4c943f`)
- **apple**: prevent chat bubble vertical overlap from constrained VStack layout (`c5b2bac5`)
- **models**: isolate global defaultModel by defaultHarness and propagate SetDefaultHarness to inherited bots (`59ec2af7`)
- **secrets**: prompt proactive request_secret usage and fix wait timeouts and target resolution (`d1310c85`)

## [v0.2.95] - 2026-12-14

### Features
- **mobile**: add LAN auto-discovery, SAS approval, and unified mesh invite onboarding for iOS and Android (`c6371b80`)
- **onboarding**: implement peer-only mesh setup, LAN discovery, and SAS approval for Web and macOS (`3c86bf8b`)
- **mesh**: add LAN mDNS discovery, SAS join requests, short-lived invites, and CLI init/join (`0978c37f`)

### Bug Fixes
- **mesh**: bind mDNS multicast per LAN interface and auto-migrate legacy remote desktop peers (`31bfcc05`)
- **onboarding**: filter RFC1918 LAN IPs, bind mobile mTLS peerId, fix NodeSettings race and CLI wrap (`7cbb3699`)
- **apple**: prevent inspector auto-collapse and eliminate sidebar resize jank (`1e20200f`)
- **queue**: prevent dashed queued bubble flicker on immediate send (`5392cbb3`)
- **mesh**: use x/sys/unix socket options in mDNS LAN discovery for Linux and Android (`3486a62e`)

### Performance
- **fullstack**: checkpoint in-progress 100x end-to-end optimizations (`bbf4a09d`)
- **ui**: eliminate jank on bot secondary chat and stage/settings return to home (`67c96447`)

### Refactoring
- **desktophost**: remove remote proxy mode and add peer mesh join and LAN discovery (`6f0e6289`)

### Maintenance
- **web**: sync embedded web dist for 0.2.91 [skip release] (`2ee16850`)

## [v0.2.89] - 2026-12-14

### Features
- **ui**: use hairline pinned divider, smooth drag reorder, and bot groups (`3a01e539`)
- **regress**: add visual regression collages and before/after comparison sheets (`1a38d762`)
- **debug**: add global hub diagnostic log pipeline and fix desktop target_offline drops (`47e15045`)

### Bug Fixes
- **apple**: reflow chat and sub-task scroll content when sidebar or inspector opens (`2caeebd2`)
- **ui**: eliminate cross-platform animation jank, settings probe stall, and Web create-bot/diaglog bugs (`c5ca04bb`)
- **hub**: remove task timeouts, recover desktop tasks across hub restart, and shorten read labels (`5b8cba00`)
- **tasks**: allow steering and queueing messages on active desktop tasks and pin stage task errors (`3d800051`)
- **chat**: promote user-steered internal replies and show bot read receipts on all user messages (`2d5ac33d`)
- **i18n**: use shared failed key in Web DiagnosticsLogsModal (`1cab3166`)
- **web**: mount DiagnosticsLogsModal via portal to avoid settings scroll clipping (`8096b205`)

### Refactoring
- **chat**: remove pill capsule framing from worklog toggles across all clients (`4b02891a`)

### Maintenance
- **web**: sync embedded web dist for 0.2.89 [skip release] (`89a32e22`)

## [v0.2.81] - 2026-12-14

### Features
- **push**: sync total unread count to app icon badge across APNs, NSE, Apple, and Android (`3fa07f45`)
- **mesh**: move harness management to devices with install-all support (`c0ce1cbf`)

### Bug Fixes
- **i18n**: restore missing client localization keys and guard static references (`45e9cdf7`)
- **stage**: avoid leaking task prompt into sub-bot composer placeholder (`ba764cf9`)
- **chat**: anchor to latest after history sync and show bottom loading indicator (`4d404c25`)
- **macos**: prevent sidebar titlebar overlap when returning from Stage and Remote Desktop (`7a62de7c`)
- **hub**: isolate async desktop tasks and notify main session on cancel or restart (`22312762`)
- **android**: add missing parentheses in DeviceHarnessesCard if condition (`acac033d`)
- **desktop**: resolve split task takeover target across backend and clients (`278e8026`)
- **desktop**: default async desktop and worker tasks to wake coordinator (`cfea2eb5`)

### Refactoring
- **ui**: remove sidebar sub-bot tree and soften bot-read indicator (`cd1fba9f`)
- **chat**: render expanded tool drawers as frameless plain-text lists across all clients (`d028ba1b`)

## [v0.2.70] - 2026-12-14

### Features
- **streaming**: stream prose in live reply bubbles with plain-text staggered thought settle and SSE resume (`57c00784`)
- add unified background task model for maintenance tasks (`7eae3726`)
- **memory**: add 3-channel Dream promotion, evidence tracking, and anti-bloat hygiene (`bad24ad3`)
- **chat**: render bottom dashed queue bubbles, guard non-user edits, and track steered bot-read status (`0c4e1e4c`)
- **macos**: render bot pebble avatars in macOS menu bar items (`f8b90362`)

### Bug Fixes
- **apple**: size ChatErrorCard detail popover and compact sheet to content height (`8b8f8abc`)
- **hub**: raise default bot timeout to 1800s and extend idle timeout on progress (`12710427`)
- **macos**: set preferredImageVisibility=.visible on NSMenuItem for macOS 27+ menu bar icons and bot avatars (`73c2afab`)
- **macos**: switch menu bar to AppKit NSStatusItem and NSMenu so bot avatars and SF Symbols render (`17e695a0`)

### Performance
- **streaming**: optimize backend streaming I/O, IPC batching, and SSE broadcast locking (`936bcbe5`)

## [v0.2.62] - 2026-12-14

### Features
- **memory**: enable daily Dream consolidation by default (`2ff649aa`)
- **macos**: redesign menu bar as native bot launcher with visibility toggle and safe failover state (`b99009f0`)
- **ui**: simplify Ripple stage view to single-page overview across Web, Apple, and Android (`b711b760`)
- **hub**: add detached runner-daemon reattach and crash auto-recovery (`a606bffa`)

### Bug Fixes
- **hub**: anchor standalone sub-bot stage cards in chat timeline (`e4c87626`)
- **harness**: guard per-step usage and warm cache hit evaluation across harnesses (`66add683`)
- **context**: capture ACP per-step usage and measure cold start from first step (`aa041c36`)
- **hub**: recover prior prose when trailing NO_REPLY follows async wakeup (`8a8bc0ce`)
- **chat**: prevent horizontal scroll overflow and high-frequency streaming lag on Apple and Web (`68281904`)

### Performance
- **apple**: eliminate iOS/macOS attachment picker drops, lag, and main-thread stalls (`b6c5bbd8`)

### Refactoring
- **ripple**: shift to coordinator-driven one-shot workers and on-demand review (`4d205df1`)

## [v0.2.52] - 2026-12-14

### Features
- **project**: add agent-managed session and persistent project focus (`80d38a82`)
- **harness**: support mid-turn steering on agy acp (`c7b2fa01`)
- **ui**: add primary bot selector and 7-day bot trash across Web, Apple, and Android (`17b48cde`)
- **hub**: add unique primary bot permissions and 7-day bot trash (`b4bcee78`)

### Bug Fixes
- **terminal**: disable inactive terminal webview textarea and touch interaction (`0a8410e1`)
- **ripple**: ignore code-span mentions, suppress NO_REPLY auto-post, and steer running members (`28a746e9`)
- **apple**: prevent blank chat and Stage sidebar scroll via windowed VStack (`98a844d7`)
- **stage**: stabilize tab bar, fullscreen edges, sidebar order, terminal keyboard, and sub-bot subpage (`5da17c1f`)
- **ci**: honor workflow_call tag input when caller event is push (`ddc370c0`)
- **apple**: fix jump-to-latest distance math, send state, and iOS 26 blank scroll (`1823194f`)

### Documentation
- **rules**: allow concurrent simulators with per-platform baseline and auto-shutdown (`a92f1cbd`)
- **rules**: emphasize repository ownership at the top of AGENTS.md (`b7c9fc69`)

### Maintenance
- **web**: refresh embedded web dist for 0.2.52 (`233b8526`)

## [v0.2.47] - 2026-12-14

### Features
- **desktop**: refine touch gestures and add connection info panel across clients (`1f37038c`)
- add workspace hyperlink Stage navigation and Bot tags across all clients (`33c0594c`)
- **ui**: refactor stage shell to native split-view hierarchy (`881b00be`)
- **ui**: open standalone fullscreen remote desktop with device picker from main menu (`1e36949c`)
- **ui**: surface Mesh embedding peers, routing status, and one-click Mesh activation across Web, Apple, and Android (`db22837f`)
- **android**: add SecretRequestCardView, secret receipts, autofill and sub-bot sync (`a717b7cf`)
- **apple**: add SecretRequestCardView, secret receipts, autofill and sub-bot sync (`b8c1dcbf`)
- **web**: add SecretRequestCard, secret receipts, sub-bot sync and i18n (`0416dbed`)
- **secrets**: add backend secret lifecycle, node storage, MCP/CLI and docs (`4aaf6f7d`)
- **settings**: add per-harness startup and cache evaluation view (`c7eff236`)
- **project**: default to conflict-free auto-sync and prevent deleted branch resurrection (`21f56f8d`)
- **ui**: add direct remote desktop shortcut to main menu across web, apple, and android (`3ad03931`)
- **ui**: sync warm bloat rotation toggle and effectiveness diagnostics across Web, Apple, and Android (`57191c3b`)
- **mesh**: add P2P StreamGitPack checkout fallback with RootCommit verification (`f35940df`)
- **composer**: persist chat input drafts per conversation across Web, Apple, and Android (`e3c4f38a`)
- **mesh**: add mesh push device replication, client_only guard, and alert dedup (`2db2cf6c`)
- **context**: upgrade TTL resolution, warm rotation, hybrid history search, and effectiveness telemetry (`485b11b3`)
- **mesh**: add deterministic mesh schedule leader election and eventlog slot dedup (`fe382b9e`)
- **mesh**: add peer-to-peer mesh embedding capability and priority routing (`254ba7b1`)
- **ui**: add steer/queue composer controls, queued tray, and running send mode setting (`92945a40`)
- **clients**: enter main view immediately and connect to hub in background (`084159f0`)
- **hub**: add mid-turn steer, persistent priority queue, and queue CRUD APIs (`6ef2a449`)
- **desktop**: add pinch zoom, trackpad mode, one-tap keyboard bar, and editable focus hint (`8acaf82e`)
- **native**: add direct script execution and stage terminal tab for apple and android (`9ceba938`)
- **clients**: add dedup, chunked upload progress, retry/cancel, folder drop, workspace refs, and thumbnails across Web, Apple, and Android (`8e408fa5`)
- **terminal**: add interactive Stage terminal, direct script run, and bot context sync (`85df0fa4`)
- **attachments**: rebuild CAS storage, read-only materialization, mesh sync, and harness media pipeline (`d83fb91d`)
- **ui**: refine user bubble tint, unread dot, and jump-to-latest scroll (`a93f2cab`)
- **cards**: expand settings catalog coverage and drop redundant recommended label (`951ac122`)
- **ui**: embed native settings controls in chat cards across web, apple, and android (`43a14a98`)
- **hub**: add universal settings proposal chat card catalog and executor (`80bdcba0`)
- **ui**: render persistent interactive chat cards across web, apple, and android (`41bd1ddc`)
- **hub**: require desktopModel and add persistent interactive chat cards (`02a6f110`)
- **tunnel**: add account-free Tailcat UDP underlay for Pebble QUIC mesh (`1fbccdc9`)
- **mesh**: enforce post-quantum TLS KEX, ML-DSA-65 auth, and packet underlays (`2bee1183`)
- **tasks**: retain completed task strip briefly and attach task footer to bot replies (`3d399a0c`)
- **cli**: add pebble mesh relay command and deployment kit (`00c2827b`)
- **mesh**: add hardened UDP and WSS port-443 relay with link fallback (`15d6a9a7`)
- **desktop**: cut peer Desktop v2 video and input over to QUIC Datagrams via DesktopMeshBridge (`ad35f364`)
- **execplane**: wire QUIC StreamAgentTurn, StreamSSH shell, and StreamGitPack split sync into Hub (`5a932514`)
- **eventlog**: wire live EventLog recording and QUIC Negentropy + CAS media sync into Hub and peer sync (`c3bf0ca0`)
- **mesh**: wire unified transport and mesh:// HTTP/WS across hub, peer pool, desktophost, cli, and libbothub (`661d0b98`)
- **routine**: allow coordinator bots to manage non-private teammate routines (`0f1310ee`)
- **ui**: redesign cross-bot handoff view as lightweight timeline across clients (`3a8475ea`)
- **web**: wire workspace sandbox, node priority, peer mesh status, task routing, and retire v1 WebRTC opt-in (`2e4a4cba`)
- **android**: wire Peer Mesh status, node priority, workspace sandbox, and task routing UI (`502f2ce2`)
- **apple**: wire workspace sandbox, node priority, peer mesh status, and task routing UI (`a31bcc1b`)
- **clients**: add per-routine harness and model settings across web, apple, and android (`0ad8c99f`)
- **routines**: support per-routine harness and model overrides (`c2e35037`)
- **harness**: isolate runtime state and strict configs across harnesses (`11f426a6`)
- **mesh**: wire live Peer Capability Mesh runtime, HTTP/DesktopHost APIs, and canonical i18n keys (`93c76841`)
- **routines**: add watch failure backoff, chat error cards, and multi-client error surfacing (`33813e93`)
- **mesh**: wire Wave 2 cross-pillar sync, durable Hub lifecycle, WorkspaceSandbox threading, and QUIC E2E tests (`7e153d3e`)
- **routines**: add centralized Settings routines manager and fix ACP/Codex session-open timeouts (`73e5d1b3`)
- **execplane**: add unified execution plane and zero-proxy capability router (`fa3202ad`)
- **mesh**: add userland QUIC P2P mesh, datagram channel, embedded SSH/SFTP, and CLI (`52d16584`)
- **eventlog**: add local-first causal event log, negentropy sync, CAS blobs, git snapshots, and state bridge (`46ba8f8a`)
- **durable**: add event-sourced durable engine and native CLI workspace sandbox opt-in (`4c14341b`)

### Bug Fixes
- **apple**: present native photo and file pickers via UIKit and sniff image bytes (`6e958cf9`)
- **memory**: separate cluster embedding policy from per-device local runtime (`0e78f2a5`)
- **harness**: keep only final assistant step text across async wakeups and tool calls (`ae6ca1bd`)
- **mobile**: keep phone landscape compact, auto-fullscreen desktop, and remove fullscreen zoom letterbox (`15afd0a4`)
- **ui**: align typography and list row sizing to each OS native standard (`781e0516`)
- **i18n**: tighten secret card copy and receipt labels (`d50b2e33`)
- **fetchutil**: allow DNS-resolved TUN fake-IP ranges for public hosts (`d01664bf`)
- **apple**: use native segmented picker everywhere and remove outer section card boxes (`76ddfb04`)
- **project**: trigger fetch after peer mirror sync and add project deletion tombstones (`04305cca`)
- **state**: create agent_deliveries priority index after column migration (`d1d779f7`)
- **apple**: prevent empty split inspector and dismiss keyboard on tap (`6231c36f`)
- **ui**: harden steer/queue keyboard shortcuts and hints across web, apple, and android (`677611d7`)
- **apple**: ignore undocked floating keyboard safe area on iPadOS (`6f9f6956`)
- **android**: harden timeline ordering, attempt-scoped preview, live turn handoff, and sub-bot anchoring (`2796dbe3`)
- **apple**: harden timeline ordering, attempt-scoped preview, live turn handoff, and ripple/sub-bot sync (`d8f24f0d`)
- **web**: harden timeline ordering, attempt-scoped preview, live turn handoff, and sub-bot anchoring (`ccfea78b`)
- **hub**: reassign queued turn metadata, serialize status broadcasts, and drain queues on reset (`13fd415a`)
- **live-activity**: replace elapsed timer with semantic status indicators (`0792e3ac`)
- **chat**: keep live turn card below retry prompt after interrupted turns (`0627ab0d`)
- **apple**: restore native macOS 26 top scroll edge fade (`267f9894`)
- **apple**: preserve dark surface contrast on touch terminal shortcut keys in light mode (`199e0601`)
- **apple**: allow terminal deep-link kind and load terminal HTML inline in WKWebView (`89742b13`)
- **stage**: preserve bot context on takeover desktop navigation (`dc96f07b`)
- **apple**: prevent working Live Activity from rendering as blank black box (`e82362cd`)
- **apple**: hide native macOS 26 hard top scroll edge under custom fade (`b1e35ce1`)
- **ui**: remove double selection pill and inset touch tab chrome in StageTabBar (`f14fe8a2`)
- **ui**: soften human takeover banners across Apple, Android, and Web (`ca512ae2`)
- **mesh**: decouple client device identity from connected node across backend and clients (`33b6d732`)
- **ui**: remove composer card borders across clients (`d521e2a7`)
- **desktop**: prevent remote host desktop from being misclassified as local self-control (`3053b324`)
- **apple**: prevent ViewThatFits fixedSize banners from inflating macOS split view (`79289625`)
- **apple**: hide composer placeholder during macOS IME composition (`34925259`)
- **web**: show offline fallback label for offline mesh peers (`748a77e4`)
- **mesh**: cache local harness probe and polish multi-platform settings layout (`6107d51c`)
- **hub**: guard remote waiting_takeover cleanup and improve desktop takeover busy diagnostics (`737f2993`)
- **hub**: remove human-wait timeouts and make request_takeover async suspend-resume (`32092b49`)
- **harness**: migrate legacy agy sessions and streamline missing-session recovery (`3d94cf24`)
- **apple**: restore macOS principal glass pill and smooth top scroll fade (`3d34b669`)
- **ui**: constrain chat task strip capsule width and truncation across Apple and Android (`c7c6841e`)
- **apple**: prevent repeatForever transaction from leaking into toolbar layout (`2d4e0ea3`)
- **desktop**: deliver StreamHub onReady when meta precedes ctrl (`90ff2542`)
- **apple**: restore native macOS 26+ top scroll-edge fade under toolbar (`c7a97445`)
- **ui**: fix macOS HubMenuPicker Form layout and Web composer focus border (`5dc0425d`)
- **web**: enforce Web WCAG, WAI-ARIA, responsive target sizes, Wails shell rules, and static guards (`81ebad6e`)
- **android**: enforce Material 3 sizing, contrast, TalkBack, insets, and static guards (`350417c3`)
- **hub**: synchronize Hub.nowFunc with atomic.Pointer (`7d53a4ae`)
- **scheduler**: align routine run timestamps with scheduler clock (`f5ca0f5c`)
- **apple**: enforce macOS and iPadOS HIG rules, sheet sizing, commands, and static guards (`f447e339`)
- **sync**: prevent stale mobile task status via SSE resync and lifecycle recovery (`82e37dda`)
- **apple**: avoid hubTouchTarget inside bordered button labels to prevent oversized controls (`0fd61437`)
- **android**: restore Material 3 48dp IconButton touch targets for cross-client parity (`3813bb60`)
- **apple**: standardize Settings control sizing, native navigation, contrast, and remove HubPrimaryButtonStyle (`7db70596`)
- **apple**: enforce iOS 44pt control sizing across primitives, chat, bots, and stage views (`86b55e93`)
- **scripts**: support agent-desktop v2.5 data array in parse_agent_desktop_window_ids (`cd91a0b2`)
- **hub**: record async bot-to-bot collab messages on recipient timeline (`c15625d4`)
- **live-activity**: reuse single unified activity with debounce and support multi-bot display (`076c52d7`)
- **web**: use standard dlg layout primitives for routine editor modal (`c0b8088a`)
- **mesh**: fail closed on unregistered display slots, empty node perms, and mesh bridge lifecycle (`95edea9c`)
- **scheduler**: respect watch probe gating on manual RunNow (`b3895ad9`)
- **ui**: keep chat search column-scoped, smooth jump-to-latest & panel transitions, fix macOS composer fade and Android PullToRefresh TopAppBar (`ab0711f8`)
- **hub**: record real ProjectID in durable task input and cancel follow-up durable streams (`d3fd51eb`)
- **desktop**: default local self-control targets to view-only with click prompt (`2782d67c`)
- **execplane**: enforce client_only and shell/desktop capability guards in router (`f5fbb13c`)
- **mesh**: bind CLI UDP on :0, scope/reauth SSH persistent sessions, fix OpenShell watcher leak (`4ca41a2a`)
- **eventlog**: enforce git hook safety flags, align HLC query order, and dedup self-replayed task events (`784c19ab`)
- **durable**: allow resuming failover, wire mirrored clock, and prevent SubmitApproval drop race (`4b795d6d`)

### Performance
- **clients**: enable remote node V2 video and 1080p cellular quality across Apple, Android, and Web (`d641f730`)
- **desktop**: stream remote node desktop via hardware V2 video tunnel and fast input (`f6770f99`)
- **desktop**: optimize macOS VideoToolbox, Linux NVENC HEVC, and cellular QoS (`cf9fc8c2`)
- **build**: slash build disk, RAM, and CPU footprint with ZGC, caps, and safe GC (`6af24847`)
- **build**: accelerate multi-target builds over 100x with cross-worktree caching (`2424385b`)
- **project**: eliminate hot-path git forks and add incremental parallel peer mirror sync (`12885e5f`)

### Refactoring
- **ui**: replace first-level card status pills with frameless indicators (`b430c6a0`)
- **ui**: trim first-level card copy across web, apple, and android (`3c2192c9`)
- **ui**: order narrow main menu toolbar as desktop, new bot, settings (`1534056c`)
- **ui**: reorganize main menu actions to B1 layout across web, apple, and android (`f5757215`)
- **settings**: regroup sidebar into 3 sections and split context/memory into sub-tabs (`602e303c`)
- **prompt**: slim PEBBLE.md and pebble-setup skill, sync stage kinds and settings catalog (`d65a8ffd`)
- **ui**: redesign sub-bot status into in-thread evolving cards and blocker-only dock (`a902b1ea`)
- **i18n**: remove legacy host and primary computer terminology (`2e1c4fa7`)
- **android**: unify mesh device scheduling and desktop settings (`dc853ccd`)
- **apple**: unify mesh device scheduling and desktop settings (`ae4ba39e`)
- **web**: unify mesh device scheduling and desktop settings (`f98cd225`)
- **mesh**: unify peer device scheduling and desktop sharing API (`10924143`)
- **desktop**: retire legacy Desktop v1 pion/webrtc transport and routes (`5abe90a0`)

### Documentation
- **rules**: document cross-platform UI compliance gates across macOS, iPadOS, Android, and Web (`b94f74f0`)
- **mesh**: align user-facing EN/zh-CN terminology for Wave 3 UI (`658388e1`)
- add Peer Capability Mesh architecture specification (`69ca0bcf`)

### Maintenance
- **merge**: rebuild web dist and tighten PEBBLE.md budget after 7-branch integration (`70cf447a`)
- **release**: default merge to main and add threshold-based auto-release (`6508fbdd`)
- **build**: persist auto-GC, launchd schedule, docs, and perf regression guards (`2197f265`)
- **i18n**: trim redundant disclaimers and verbose helper copy (`c8fe9eef`)
- **secrets**: improve Stage sidebar input contrast on Web and Apple (`b0e86e1f`)
- **web**: rebuild embedded dist for 0.2.35 (`ed27c529`)
- **nativecheck**: guard macOS 26 top scroll-edge fade and toolbar background (`a65c155f`)
- **web**: rebuild dist for v0.2.19 (`241a886d`)
- **hub**: wait for persisted reply in main-bot takeover wakeup test (`2f6372d3`)
- **ui**: lighten interactive chat card visual hierarchy across all clients (`1c5c953a`)
- **web**: align chat task strip to compact single-layer capsules (`8522b5d3`)
- **release**: include predator deploy in merge-to-main workflow (`35da35f2`)
- **release**: include predator deploy in merge-to-main workflow (`36d43b88`)
- **release**: include Mac mini reinstall in merge-to-main workflow (`7a5a204d`)
- **nativecheck**: add iOS/Android control sizing, contrast, and primitive regression guards (`8911999d`)
- **web**: rebuild embedded internal/web/dist for Wave 3 Web UI (`657b9e40`)
- **regress**: seed routine harness and model override fixture (`e63ef09e`)

## [v0.2.0] - 2026-12-13

### Features
- **release**: add local dev bump, anti-double-bump, Latest guard, and silent unpublished peer fallback (`5a5c50b9`)
- **cluster**: add version compatibility gates and node-network auto-update (`b759d4f7`)
- **hub**: deterministic mid-session model switch, multi-project context staticization, and project memory scope (`ea800550`)
- **chat**: add in-chat search, jump-to-latest button, and Android M3 polish (`72198b45`)
- **projects**: add cross-device project context injection and local/remote worktree isolation (`04972290`)
- **projects**: add safe bot project registration, mount deduplication, and chat scroll fixes (`1d81e85c`)
- **live-activity**: redesign Pebble Live Activity and Android ongoing notifications with bot identity and recent tools (`5223a8c1`)
- **android**: add P1.5 project allowlists, clone badges, cluster join wizard, queued indicator, and clone-aware notifications (`2b4cae0f`)
- **apple**: add P1.5 project allowlists, clone badges, cluster join sheet, queued indicator, and clone-aware Live Activity (`b68212fe`)
- **web**: add P1.5 project allowlists, clone badges, cluster join wizard, and queued indicator (`585af9ae`)
- **i18n**: add shared P1.5 bilingual keys for project scope, clone badges, cluster join, and queued status (`f3b07f19`)
- **p1**: wire AllowedProjects portable sync & expand archcheck guards (`809fa355`)
- **sync**: wire auto-sync loop, safe portable merge, echo-free session sync, cluster join & tailscale failover probe (`31e7ef29`)
- **desktop**: enforce control leases, physical HID idle yield, and async desktop_task (`9b2e5ddb`)
- **hub**: coalesce ripple coordinator wakes, hydrate clone attribution, and make live activities clone-aware (`85af5f81`)
- add multi-project bot allowlists, turn-1 project context, and node workspace path jailing (`e48f5365`)
- **harness**: enforce P1 harness contract, sub-bot persona isolation, and doc sync (`e38191d0`)
- **routines**: fix Workspace toolbar pill, expose routine run history and watch status, and improve routine alerts (`f04ce68a`)
- **release**: add automated Release PR workflow and build commit SHA display (`833c1cae`)
- **ui**: restore platform-native mobile chrome, icon scaling, chat header polish, and haptics (`0c8a702c`)
- **ui**: align typography to iOS HIG with native Dynamic Type scaling (`99afc50b`)
- **chat**: align bot list, chat bubble rails, and unified live worklog with 600ms vaporize (`176dd375`)
- **health**: add GET /api/health, pebble health CLI, and ACP transient resume fix (`bef7649e`)
- **apple**: sync routine runAt, timezone, and watch probe UI (`71bdb555`)
- **android**: add routine runAt, timezone, and watch probe UI (`23ed07fd`)
- **web**: add routine runAt, timezone, and watch probe UI and i18n keys (`cd0775d0`)
- **scheduler**: add zero-token watch probe, runAt, timezone support, and reliability fixes (`bf465267`)
- **android**: realtime turn progress card, context ring, and composer input upgrades (`cfad68ca`)
- **apple**: realtime turn progress card, context ring, and composer input upgrades (`bf719460`)
- **web**: realtime turn progress card, context ring, and composer input upgrades (`05b3604e`)
- **hub**: stream live turn progress events with enriched payloads (`e44844b8`)
- **i18n**: add realtime progress and composer input strings, update composer design spec (`75dd2f26`)
- **remote-desktop**: add in-page and system fullscreen modes across Apple, Android, and Web (`771443b1`)
- **channel**: wire desktop v2 video/control WS, v1 hardening, i18n sync, and integration tests (`63c8ba3c`)
- **apple**: implement remote desktop v2 client, watchdogs, decoupled control WS, and decoder fixes (`3e21f337`)
- **desktop**: harden SCK/StreamHub v2, add QoS v2 and native macOS CGEvent input (`f804a097`)
- **web**: implement remote desktop v2 client, WebCodecs AVCC, PointerEvents input, and watchdogs (`c67bd425`)
- **android**: implement remote desktop v2 client, async MediaCodec, decoupled control WS, and watchdogs (`ea802d00`)
- **desktop**: add v2 wire codec, golden vectors, proxy Origin guard, and peer tunnel pool (`582581c3`)
- **project-sync**: wire backend config, node sync agent, hub registry, and smart http (`6755d191`)
- **web**: implement Projects Git history sync Settings UI (`8a94c8c2`)
- **android**: add Project Git History Sync client, store, and Material 3 settings UI (`0bc58444`)
- **apple**: add Project Git History Sync UI, API client, store, and deep links (`b84a9d3c`)
- **cli**: add pebble project API client, CLI subcommands, and agent skill guidance (`1d7cf588`)
- **i18n**: add shared bilingual keys for Project Git History Sync UI (`0a4adf45`)
- **chat**: cache chat history locally with ETag revalidation across all clients (`220615d4`)
- **project**: implement Git history sync engine and canonical contract (`cfb3df59`)
- **ui**: adopt native scroll-edge transitions across Apple, Android, and Web (`1025d95e`)
- **cross-platform**: add Windows support and Parallels Win/Linux regression (`bb9c709f`)
- **mobile**: add Pebble mascot to mobile connecting loading screen (`45f506c6`)
- **orchestration**: Wave 2 project-scoped Ripples, worktree APIs, security boundaries, and playbook updates (`1d9a3bcc`)
- **apple**: align worktree contracts, 409 conflict display, and native land/rollback/close controls (`23d320d5`)
- **web**: align worktree contract, 409 conflict UI, and ripple dialogs (`14594f0f`)
- **android**: align worktree contracts, 409 conflict display, and native dialogs (`64010bd3`)
- **i18n**: promote and add shared worktree/ripple keys (`540dea80`)
- **worktree**: harden git worktree engine, target-branch integration, locking, and GC (`cee405b1`)
- **harness**: isolate external worktree configs, fix remote ripple env, harden bootstrap (`a95c47d8`)
- **hub**: add durable delivery mailbox, post-consumption ripple cursor, task harness bindings, and async bot replies (`7b4c7061`)
- **desktop**: add browser mode, lean prompt, and scratch workdir for computer-use workers (`63f40056`)
- **hub**: add dual-layer cross-harness sessions and delta handoff (`bba05209`)
- **tasks**: add dispatch_seq fencing for local and remote bot tasks (`8c4269f9`)
- **sse**: add hubEpoch cursor and resync_required gap signaling (`11b0092a`)
- **regress**: add pluggable device drivers, macOS cmd channel, and auto-build to ui-regress (`82764b8a`)
- **android**: add ephemeral connect and Stage sub-tab deep links (`cafbffed`)
- **apple**: add ephemeral connect, regression cmd file channel, and Stage sub-tab deep links (`911427b7`)
- **web**: support Stage sub-tab and scroll params in hash routes (`89f11243`)
- **ripple**: add Ripple orchestration, bubble-less sub-bot sessions, and inline user image links (`7b52686c`)
- **e2e**: add real screen/desktop tool presets and stabilize multi-platform regression (`a8b51f86`)
- **e2e**: add real remote model regression workflow and client deep-link/test hooks (`6bcc5ae1`)
- **web**: add URL hash regression routing and unit tests (`320c3c80`)
- **android**: add regression deep link routes and JUnit tests (`c0953044`)
- **apple**: add regression deep link router, macOS isolated regression mode, and route tests (`8ea4a862`)
- **chat**: display human-readable model names from upstream metadata and slug formatting (`5f01d4c1`)
- **update**: add L1 graceful-drain self-update with local artifact and idle-wait support (`e91b9be5`)
- **chat**: fix pi stderr model listing and merge thinking-level model variants (`abc106b7`)
- **native**: use native Form and add harness brand icons in chat composer and settings (`81142198`)
- **chat**: fold native agent replies by default behind agent_reply role (`89358766`)
- **context**: add 300K context fill-level gauge and post-turn /compact auto-compact (`ceb74fd5`)
- **memory**: add optional on-demand local llama-server GGUF embedding service (`358cf0dc`)
- **update**: bypass GitHub API rate limits with static manifest and web fallback (`16b1dae0`)
- **chat**: redesign error messages as centered pill with native detail popup (`c4263608`)
- **context**: add context stats telemetry, chat visibility toggle, and fix multi-step token accounting (`4bf67619`)
- **settings**: split Context tab across Web, Apple, and Android and expose seedMaxChars (`6641ee0a`)
- **stage**: use liquid glass bot switcher on macOS and deduplicate wide-screen switchers (`114f9f68`)
- **desktop**: add multi-host fleet, multi-device stage grid, and CLI viewer focus (`ab9c2b51`)
- **backend**: wire cache-aware session rotation, manual cache prober, history search, and CLI/MCP (`3941a841`)
- **stage**: add avatar bot switcher dropdown to stage toolbar (`1d7be913`)
- **android**: add session context rotation settings and prompt cache windows UI (`f638f3d9`)
- **apple**: add session context rotation and prompt cache window UI (`0f841fe7`)
- **web**: add session context rotation and prompt cache windows UI (`04e27340`)
- **cachewindow**: add provider-aware prompt cache window estimator and active prober (`ab8ec547`)
- **storage**: add session context config, harness cache telemetry, and cache window storage (`5df600b5`)
- **pairing**: include access token in copied pairing links and flatten UI (`4dffbd9f`)
- **android**: show configured placeholder for embedding apiKey via hasApiKey (`da042e8a`)
- **hub**: wire native pebble memory across hub, mcp, cli, http, and scheduler (`199cab74`)
- **memory**: implement file-first Pebble memory engine, SQLite derived index, and Dream consolidation (`a993a941`)
- **apple**: native pebble memory ui (`00132170`)
- **android**: native pebble memory ui (`2f1c5d8c`)
- **web**: native pebble memory management ui (`a354b55e`)
- **ui**: place routines above tasks across web, apple, and android (`5c03ffd2`)
- **stage**: move task detail into fullscreen stage tabs and dock active tasks above composer (`c0713318`)
- **android**: refactor fullscreen Stage into generic multi-tab shell and sync i18n (`4565581d`)
- **apple**: refactor fullscreen Stage into generic multi-tab shell on macOS and iOS (`01d6cb2b`)
- **web**: refactor fullscreen Stage into generic multi-tab shell with unified right card (`d0febc43`)
- **stage**: persist latestStage, stage jump cards, and workspace open_stage routing (`3c477807`)
- **tasks**: wire remote WS execution, worktree checkpoints, and harness hardening (`a7da9271`)
- **native**: add Layer 2 task visibility and remote node agent UI across Apple and Android (`94979b7b`)
- **web**: add child-task visibility, inspector drawer, and remote node agent capabilities (`c4f0c7b8`)
- **hub**: add durable concurrent BotTask orchestrator engine (`be1bc295`)
- **node**: add bidirectional WebSocket transport and remote harness executor (`f992f7a3`)
- **ui**: add software update banner and settings controls across web, Apple, and Android (`4e3ed5d3`)
- **update**: add GitHub Releases update checker, HTTP API, SSE broadcast, and CLI (`0ddc6dcc`)
- **version**: add unified SemVer management across Go, Web, Apple, and Android (`f29261ad`)
- **theme**: switch light palette and app icons to pure white scheme A (`1dc398f8`)
- **settings**: convert system notifications permission row to toggle switch (`829e227a`)
- **icons**: redesign macOS menu bar and desktop tray icon (`71d6d980`)
- **mobile**: hide hero header while scanning and make form scanner edge-to-edge (`eec5a3d1`)
- **mobile**: enlarge QR scanner viewport, hide hero avatar while scanning, and improve autofocus (`debcc31c`)
- **unbox**: request system permissions during onboarding across clients (`bdb82985`)
- **apple**: support photo library QR upload and align iOS scanner UX with Android (`d65d0062`)
- **native**: sync permission mode and approval UI across Apple and Android (`27bf6d50`)
- **web**: add permission mode switcher and approval cards (`10e43407`)
- **harness**: add permission modes and interactive approval pipeline (`52941df0`)
- **clients**: add capability negotiation, outdated hints, and desktop frame fallback (`ba0394bf`)
- **hub**: add safe model/settings CLI guardrails and pebble-setup skill (`52cb96fa`)
- **protocol**: add protocol version and capability negotiation with legacy fallbacks (`6341788e`)
- **desktop**: support per-bot multi-screen binding and browser isolation (`2f99a31d`)
- **android**: upgrade to Material 3 Expressive and Material Symbols Rounded (`58641e8c`)
- **clients**: polish stage left chat card UI, split toolbar icons, and add slide animation (`4d394db2`)
- **clients**: move bot info to title sheet and keep borderless screen + routines in right panel (`69f2c53e`)
- **clients**: move bot info to title sheet and keep borderless screen + routines in right panel (`674884c3`)
- **android**: add native Kotlin/Compose Pebble client and unify bot-scoped accent colors (`bc8fd410`)
- **macos**: refactor macOS client to native SwiftUI with Go host-daemon (`b25d695b`)
- **stage**: add workspace file explorer and unified stage shell (`ea8b5033`)
- **markdown**: unify full GFM, LaTeX math, and safe HTML rendering across clients (`16cd4edc`)
- **mobile**: add settings slide transition, custom sort menu, and floating chat composer (`fcecaea0`)
- **mobile**: align Android settings to two-level navigation matching iOS (`230f6d9b`)
- **harness**: complete slash commands, skills, agents, and @bot routing (`7b5b65ff`)
- **mobile**: replace manual pairing fields with single paste box (`b38f8abd`)
- **onboarding**: center layouts, add page transitions, unify sage Pebble color, and enable desktop Step 1 Back (`d1e2afb3`)
- **onboarding**: add Pebble mascot guide, tighten copy, and unify mobile hero splash across iOS/iPadOS/Android (`6223c0dc`)
- **onboarding**: embedded Tailscale sign-in, localized desktop status, flat layout with bottom progress bar (`e802a33a`)
- **onboarding**: true full-screen layout, official SVG icons, and unified install flow (`e0e42718`)
- **onboarding**: full-screen harness setup, official icons, i18n descriptions, and fix overlap (`3bb1d0ee`)
- **onboarding**: add Tailscale desktop setup, harness icons, and step-1 default model config (`c89e7aaf`)
- **onboarding**: add cross-platform mobile and desktop download guidance (`5e94ea56`)
- **harness**: add Grok CLI via ACP with one-click install and login (`616fc5f2`)
- **settings**: add GitHub star entry across clients and remove empty-chat suggestions (`01a4dab0`)
- **onboarding**: add ACP/Codex harnesses, one-click install & login verification (`161e1838`)
- **sync**: add N-way vector-clock file sync, tombstones, schedule merge, git self-heal, and multi-fallback (`f0854d44`)
- **push**: add APNs push, iOS Live Activities, and Android progress notifications (`d500a1d1`)
- **failover**: add routine failoverPolicy, primary heartbeat probe, and mobile dual-host fallback (`448dddb5`)
- **sync**: add cursor-based delta sync, cross-host handoff, and desktop failover (`38525a89`)
- **sync**: add portable config split, peer file sync, git checkpoint, and optional webdav (`3a77e236`)
- **desktop**: add temporary active desktop target switching (`6ac62d66`)
- **settings**: support Magpie semantic search and Remote Desktop i18n (`06fc5854`)
- **apple**: unify iPhone/iPad list, settings navigation and styling (`0cf9d15c`)
- **desktop**: native ScreenCaptureKit 4K60 HEVC/H264, embedded Pion WebRTC, and adaptive bitrate (`8986bd45`)
- **desktop**: add desktop permissions settings, fullscreen remote desktop, and bot chat sidebar (`b8547b22`)
- **branding**: rename app and default assistant to Pebble (`e65b4972`)
- **settings**: add defaultHarness setting across backend and all clients (`919088fb`)
- **icons**: add light and dark celadon pebble bot app icons (`15f89138`)
- **mobile**: add model candidate pickers when creating or editing bots (`94419e94`)
- **settings**: put general first, split memory tab, and guard unsaved exit (`3c491a17`)
- pass through harness slash commands, add / and @ autocomplete, and support inbound attachments (`3687e8b4`)
- **ui**: adopt pebble C parametric animated avatar as default bot icon (`4608c816`)
- show timestamp, tool call count, and total duration on replies (`02705b2a`)
- **mobile**: add startup connection gate before bot list (`f34b9c64`)
- add explicit send_message output convention and collab panel (`58c9eba8`)
- add built-in Tailscale (tsnet) access and adaptive H.264 WebSocket desktop streaming (`e7543092`)
- **bot**: allow custom avatar and color, align chat header avatar, smooth exit transitions (`a2157c2c`)
- support interactive harness question cards across backend and clients (`58a568f1`)
- **web**: modularize 4-layer styles, design tokens, and reusable view transitions (`b475237c`)
- **linux**: add headless virtual desktop lifecycle, idle sleep, and agent-desktop fallback (`3ea2452c`)
- **mobile**: sync Android home and type scale with iOS; polish iPad layout (`7798d645`)
- **apple**: drop native macOS target, compact iPhone home, larger type (`0a397d99`)
- **magpie**: open a configured Magpie web address from remote clients (`471da63d`)
- **magpie**: show taken-over models read-only and open Magpie for management (`14c24900`)
- **apple**: native SwiftUI client for iOS, iPadOS and macOS (`9892f6a1`)
- support cron schedules and inbound/outbound webhooks for routines (`3b946f3b`)
- **ui**: inline edit bot details with save-on-dirty footer and complete i18n (`1e9fe2b4`)
- **desktop**: run computer-use tasks in isolated lightweight worker (`9a29d179`)
- **unbox**: add agy harness detection and i18n support (`f1efcc6b`)
- **scheduler**: isolate routine turns with receipt delivery, hot reload, and multi-client UI (`a7ac15f2`)
- add agy harness, i18n, accent/bot color isolation, detail layout improvements, and stable macOS signing (`4f2a34d2`)
- build zero-to-ready unbox onboarding journey across desktop, web, cli, and mobile (`d5aff262`)
- add SQLite session recall, BOT_HUB.md injection, and Magpie Memory pass-through (`c6bfcbe1`)
- **mobile**: sync theme, per-harness defaults, USER.md, and bot edit/delete (`21555855`)
- integrate remote desktop, native magpie management, and multi-client UI (`e802ccf0`)

### Bug Fixes
- **state**: defer idx_memory_docs_project creation until project_id migration runs (`5e8ddf25`)
- **android**: use PebbleSwitch for bot toggles and fix DevicesMatrixCard i18n keys (`9e7167c6`)
- **apple**: align ClusterJoinSheet toolbar button style for macOS disabled contrast (`774b5e0e`)
- **web**: align ClusterJoinAppliedSummary projectCollisions type (`771f650c`)
- **push**: fix notification tap crash, show bot avatars on notifications, and remove avatar tap dead zone (`3aed2459`)
- **sync**: redact peer tokens in join/manifest responses and persist pull cursor after import (`a3bbe9c4`)
- **desktop**: normalize coordinator targets across ScreenState and takeover lookups (`ba5a1cdd`)
- **ios**: add aps-environment entitlement and detect APNs env from provisioning profile (`0b6210c1`)
- **hub**: resolve P0 orchestration, handoff, token-safety, and IM purity bugs (`5f1e2b34`)
- **sync**: order messages chronologically and unify state/media sync path (`cc498c3c`)
- **chat**: place same-turn worklog pill above assistant bubbles across all clients (`e8d8501f`)
- **tunnel**: auto-reconnect Tailcat client when remote server restarts (`3d9ff4ce`)
- **desktop**: use constrained VBR and AUD on h264_nvenc for low-latency Linux streaming (`32cdf5b6`)
- **desktop**: eliminate remote desktop freeze, Linux input failure, and Apple frame storm (`1fafb735`)
- **scheduler**: issue short-lived bot-scoped token for watch probes (`d60468c7`)
- **hub**: harden turn/task retries, queue atomicity, delivery recovery, and SIGTERM drain (`974371fe`)
- **harness**: harden agy/ACP session resume, SystemPromptAppend, env pool digest, question timeouts, and dsh cancel isolation (`ff9b3d65`)
- **mcp-node**: concurrent MCP dispatch, long-running API timeouts, WS reliability, and desktop task fixes (`acc26741`)
- **compact**: harden /compact passthrough, window telemetry, and supportsCompact settings (`4f240f97`)
- **android**: migrate composer to TextFieldState receive-content, harden live turns and drag-drop permissions (`1622de30`)
- **apple**: decode epoch ms liveTurn, enable native image paste, and harden Stage/composer UX (`6b4609cf`)
- **web**: harden live turn hydration, Stage context ring, and composer drop/paste parity (`4cdd5598`)
- **hub**: harden realtime live turn streaming, SQL excludeChunks, harness deltas, and isolated task attachments (`b740cb60`)
- **desktop**: restore fullscreen floating bar and streaming param lost in v2 merge (`c5725e7b`)
- **hub**: resolve project workdir for ripple worktree pre-validation (`07140173`)
- **desktop**: recover streams hidden-mounted in background tabs and keep control WS retrying (`09e94bd1`)
- **memory**: index single-file writes for symlink-resolved paths (`0a7dcbb6`)
- **hub**: resolve deepest existing ancestor in evalCleanPath (`eb5c4730`)
- **hub**: reclaim worktrees, temp_dirs and hidden refs safely (`c3beb727`)
- **project-sync**: address backend security, partial patch, and concurrency findings (`37b2101d`)
- **web**: preserve defaultBranch auto-detection, upstream sync outcomes, and clearUpstream (`af217a60`)
- **project**: harden git execution, ShadowWIP, SmartHTTP, and timestamps (`76bd3ac7`)
- **hub**: defer ripple quota/failure board posts past run.done and restrict explicit mentions (`bf4ccb6d`)
- **hub**: preserve harness sync cursor on zero-turn bounce, fence cancel dead-lettering, and avoid mid-turn session leak (`68143da6`)
- **subagent**: enforce workspace/env/browser isolation and lightweight dream (`d4764e88`)
- **tasks**: guard StartAgentTask activeTasks cleanup and finalizer dispatch_seq checks (`52de8ffc`)
- **web**: validate https release URLs, add proto=2 to SSE/WS, and polish ChatView/StageFilePreviewPane (`0e0ccbc9`)
- **cli**: harden Wails restart, CLI/MCP/window, and helper scripts (`7eb966d3`)
- **regress**: wait for web boot splash exit in web_wait_settle (`b8178ae2`)
- **desktophost**: check preemption before cancel() so Start error states are reported (`dc9f53f0`)
- **security**: harden release CI, self-update, fetchutil, push, and desktophost (R3) (`94dabe1a`)
- **harness**: resolve M2-P1-5 and harness/mcp/cli/pebbleapi P2 bugs (`c4e91617`)
- **channel**: abort stalled SSE writers on shutdown and validate local-embed mirrorUrl (`d02dac61`)
- **hub**: remediate M2-P1-1..4 and Hub/Channel/Node/CacheWindow P2 bugs (`a179d4a5`)
- **sync-state**: remediate Module 3 P1s and reliability P2s across syncer, cluster, scheduler, state, and memory (`0d9a5c16`)
- **clients**: remediate remaining Web, Apple, and Android P2 audit issues (`2537b6dd`)
- **desktop**: remediate M1-P1 SCK UAF and M1-P2 desktop/tunnel hardening (`d6c05515`)
- **backend**: remediate Phase 2 Section A regressions and P0/P1 gaps (`a747bcce`)
- **harness**: remediate Phase 2 P0/P1 audit regressions across harness, memory, and desktophost (`37e401cc`)
- **clients**: remediate Phase 2 Web, Apple, and Android regressions and P1s (`9cc0861a`)
- **android**: remediate P0/P1/P2 audit security, grid, and lifecycle issues (`b447c797`)
- **apple**: harden deep links, external URLs, storage, SSE lifecycle, and composer (`7ec98ee5`)
- **web**: remediate P1/P2 audit findings and restore embedded dist assets (`4d9567e7`)
- **channel**: enforce privateSessions on scoped bot mentions, commands, routines, approvals, and questions (`ff84e369`)
- **hub**: remediate Round 1 P0/P1/P2 audit findings across hub, channel, node, and pebbleapi (`ed3e9693`)
- **harness**: resolve P0/P1 process pool, lifecycle, and permission race bugs (`7e85a9f4`)
- **security**: remediate infra, desktophost, syncer, push, and release findings (`35e66667`)
- **memory**: harden path isolation, embedding concurrency, conflict indexing, and llama lifecycle (`d2504781`)
- **settings**: surface save errors, harden cross-version saves, and fix tab handler races (`8cd861df`)
- **regress**: sort comm inputs, handle adb CRLF, trim CSV args, and guard CI Go version (`f9845b7d`)
- **tests**: eliminate test race conditions in harness setup and desktophost (`d5009a81`)
- **chat**: decouple long-running turns from HTTP disconnects and surface cancel errors (`590bca06`)
- **update**: wait and retry macOS open -g relaunch in ApplyAppSwapHelper (`6c54fc9a`)
- **cachewindow**: keep passive zero-cost cache observation enabled by default (`12c92ca3`)
- **cachewindow**: resolve session rotation and token consumption audit findings (`25d746b9`)
- **stage**: harden tri-platform bot switching consistency and add stress tests (`7f0773d7`)
- **cache-window**: infer agy provider by model prefix and preserve sibling bot sessionContext overrides (`158097f9`)
- **clients**: restore native macOS inspector, share desktop stream to fullscreen, and polish preview card (`e1c405b5`)
- **harness**: only allow installed harnesses, surface default model beside default harness, drop per-harness overrides (`af7b1ce6`)
- **ui**: keep loading buttons in place and refresh stage entry icon (`52864ce5`)
- **web**: wrap memory settings card headers cleanly on narrow viewports (`e7fee420`)
- **web**: wrap magpie injected harnesses and align memory card header actions (`cb06a030`)
- **apple**: show configured embedding api key placeholder via hasApiKey (`a0334d88`)
- **hub**: enforce private bot isolation on memory status, dream plans, and path/id reads (`ae1cb0e3`)
- **web**: read memory.embedding.hasApiKey for masked placeholder (`7ad41063`)
- **memory**: preserve isolated coexistence, guard config with RWMutex, enforce Dream scope isolation, and fix Patch title order (`9b07342c`)
- **apple**: preserve memory index content, settings fields, line count, and reindex response (`102e0345`)
- **android**: avoid stale memory settings dirty/config closures and fallback to snippet on edit (`49d3f4fb`)
- **harness**: isolate opencode sqlite db from host user data (`81a5150f`)
- **web**: prevent task inspector drawer sections from shrinking (`4b79294c`)
- **apple**: apply native appearance directly so switching to system theme updates immediately (`72220c6a`)
- **ui**: unify chat composer control heights and fix macOS permission menu alignment (`152a4a3e`)
- **i18n**: remove backend Chinese leaks and add automated CJK guard (`622651a6`)
- **desktop**: prevent macOS screen recording permission storm and warn on ad-hoc signing (`435ee516`)
- **i18n**: localize permission prompts and remove client Chinese leaks (`12598840`)
- **web**: refine approval card border and narrow composer layout (`6de16678`)
- **desktophost**: probe authenticated /api/meta PID to keep /healthz minimal (`1d1fa45d`)
- **auth**: sync local API token rotation and recover from 401 across host and Apple client (`2346ea38`)
- **apple**: replace macOS inspector with trailing panel to prevent layout crash (`70946e96`)
- **ui**: show non-magpie harness models and fix per-harness model pickers (`c3da2133`)
- **harness**: stabilize native and magpie model discovery and startup warmup (`e5836460`)
- **clients**: reuse unsaved exit guard in mobile settings (`18d7ec8b`)
- **desktophost**: ignore stale auth cookie when bearer token is present (`a838a5a8`)
- **android**: turn off QR scanner torch and unbind camera on scan success or exit (`e0b9b1a3`)
- **apple**: restore remote pairing and unify cross-platform sidebars, sheets, and inspector (`91b16bce`)
- **macos**: sync Stage window dark appearance on desktop tab (`5bbaca29`)
- **mobile**: include bottom inset in Edge-to-Edge Android keyboard offset (`81558a09`)
- **desktop**: align remote desktop settings buttons and macOS permission prompts (`10e71ed9`)
- **mobile**: lift floating chat composer above soft keyboard on Android (`96076f2d`)
- **web**: float chat composer over scroll area to eliminate black bottom cutoff (`501567d1`)
- **mobile**: use pure-Go outbound route probe for Android netmon (`6c80f7b7`)
- **mobile**: fix Android 11+ tailcat netmon interface lookup and splash screen (`f374059c`)
- **apple**: sync QR camera preview rotation with device orientation (`0aeaafe3`)
- **mobile**: shrink onboarding hero avatar to 104 (`5f626ab8`)
- **mobile**: enlarge and center onboarding hero above bottom actions (`b68de4e0`)
- **mobile**: anchor onboarding hero to the bottom (`9004ca05`)
- **onboarding**: instant upward ModelCombo dropdown, prefetch models, and fix agy/pi cache poisoning (`690ef4ca`)
- **apple**: remove leftover merge conflict marker in SettingsView (`91445b4a`)
- **mobile**: accept undefined initial URL in deep link handler (`2d473be6`)
- **mobile**: sync Swift home bar/search, fix settings typography overflow, and tighten AGENTS.md (`a030c797`)
- **apple**: fix ChatView body brace after merge (`913f86eb`)
- **settings**: prevent false unsaved changes prompt across clients (`c26aca39`)
- **apple**: fix desktop chat toggle button foreground color (`78c60928`)
- **ui**: unify Pebble C parametric avatars, fix picker overflow, and enlarge bot app icons (`8144e55d`)
- **mobile**: fix model loader hook order and Set check (`ed15a324`)
- **mobile**: declare okhttp3 dependency in bothub-tunnel android module (`a6a7a79f`)
- **settings**: separate native CLIs from Magpie and allow native model selection (`ed8fa132`)
- **harness**: isolate native vs magpie model lists per harness and strip agy spinner (`7461cd72`)
- **apple**: iPad sheet sizing, search field polish, trim remote settings (`a3e662d9`)
- **mobile**: add inline model picker for Magpie harness switch (`8d7dcfdd`)
- **web**: auto-switch Magpie harness model on dropdown selection and hide redundant Switch button (`94b12079`)
- **mobile**: trigger iOS wireless data permission before starting tailcat tunnel (`22ed7db8`)
- **web**: set #root height to 100% so app layout fills viewport (`0648f632`)
- **desktop**: localize macOS permission usage descriptions in Info.plist (`5e552cd0`)
- **desktop**: prevent macOS permission prompt storm when opening remote desktop (`8a245092`)
- **ui**: document unified type scale and keep traffic-light inset native-only (`a57c4047`)
- **ui**: stabilize window resize, unify settings button, simplify chat header, and make settings full-window (`f934967a`)

### Performance
- **desktop**: optimize cellular and mobile remote desktop across tunnel, server, Android, Apple, and Web (`d4a20c34`)
- **regression**: enforce machine-wide single-simulator serial policy (`03025c85`)
- **hub**: cache bot status off-lock, pre-encode SSE frames, and enforce protocol (`d6bf1ebb`)
- **state**: tune WAL reader pool concurrency and cache host ID (`b0e90ae9`)
- **state**: add WAL readDB pool, memory search/sync caches, and push token CAS (`c49bdcae`)
- **build**: optimize Go, tunnel, Apple, Android, and Web build efficiency (`7aab8ecd`)
- eliminate idle CPU/GPU redraw loops and optimize stream and render hot paths (`91638402`)
- **build**: optimize Go, tunnel, Apple Swift, and Android Gradle build speed (`314949ba`)
- **harness**: optimize process pool, ACP/Codex wiring, and OpenCode/Dsh efficiency (`99de4d48`)
- **onboarding**: cache harness auth checks, pre-warm desktop startup, and support BOT_HUB_DATA_DIR (`90af1e7c`)

### Refactoring
- **ui**: unify all model selection across Apple, Android, and Web (`3eb3e6fb`)
- **regress**: drop hardcoded DDL and add pluggable sandbox fixtures (`befc1d3c`)
- **memory**: decouple Magpie into optional compatibility layer across Go, Web, Apple, and Android (`9adc8744`)
- **settings**: adopt System Settings grouped hierarchy across Apple, Android, and Web (`d0f91e17`)
- **update**: extract shared fetchutil and split apply.go (`a549226d`)
- **i18n**: introduce canonical i18n source and client dictionary generator (`17c9de39`)
- **harness**: extract shared ACP JSON-RPC protocol primitives (`3d0312e7`)
- **chat**: place permission mode above contiguous provider list in chat settings (`e7b8643f`)
- **permissions**: unify permission modes to 3 tiers (auto, ask, plan) with legacy edit compatibility (`451739e9`)
- **chat**: 2-row floating composer card and chat settings sheet (`7b221b2e`)
- **cli-mcp**: unify bot API client, slim MCP primitives, and isolate workspace context (`e3bba68d`)
- **apple**: restore native Menu bot switcher on macOS (`95b35662`)
- decouple Magpie gateway and provider CRUD across backend and clients (`4155b767`)
- **web**: split large UI, hook, CSS, and i18n files (`001fddbd`)
- **android**: split large UI, store, and i18n files (`1b702438`)
- **apple**: split large UI and store files into focused modules (`e5b28938`)
- **channel**: split desktop.go into control and stream handlers (`5574860c`)
- **push**: split manager.go into manager, delivery, and preview (`e1dd6504`)
- **harness**: split codex, agy, opencode, and magpie drivers by concern (`c3bcf7f6`)
- **desktophost**: split host.go into core, modes, and tailscale (`48b31fb4`)
- **node**: split agent.go into core, desktop, and shell execution (`2aca5764`)
- **cli**: split commands.go by subcommand domain (`e9a74526`)
- **state**: split store.go into store, sessions, messages, recall, and routines (`8ce27edd`)
- **config**: split config.go into schema, validation, workspace, and persistence (`e6d94921`)
- **channel**: split http.go and http_test.go by resource domain (`192f2db5`)
- **hub**: split hub.go and hub_test.go by domain (`5df09830`)
- **settings**: reorganize settings IA, reorder defaults & bot models to top, and align with main (`46052a94`)
- **mobile**: prompt unbox permissions directly on launch without interstitial (`5622ab75`)
- **unbox**: simplify harness selection and group permissions by scenario (`b4d4249b`)
- **apple**: rename Xcode project, targets, and identifiers to Pebble (`9f386d07`)
- **branding**: rename CLI, MCP, env vars, and workspace glue to pebble (`a1929318`)
- **apple**: unify cross-platform SwiftUI form primitives and remove UI #if os() forks (`62d4ce13`)
- **ui**: unify 6-tier typography, native macOS settings, and stage toolbar (`5319459e`)
- **onboarding**: unify unbox into fullscreen page and split steps (`bbe5e254`)
- **desktop**: migrate setup page to React and fix sqlite slot_key migration (`19a9e8c7`)
- **apple**: unify iPhone and iPad navigation and inspector layout (`604db851`)
- **ui**: remove global app accent and keep accent colors per-bot (`9b346d2a`)
- remove telegram channel, simplify routine form, and add resizable sidebar (`4906cbab`)
- **mcp**: slim MCP to 6 core primitives and add full bot-hub CLI (`6eb01aaa`)
- **web**: migrate embedded Web UI to Vite + TypeScript + React (`831ae874`)
- **desktop**: switch agent control to agent-desktop/agent-browser and bundle app deps (`4ce54d12`)

### Documentation
- **rfc**: add P2 Rust architecture RFC for pebble-net, pebble-hostd, and pebble-sandbox (`2acc4f4f`)
- **rules**: add orchestration/context and distributed/desktop architecture rules (`13206be2`)
- **rules**: switch iOS physical and simulator targets to iPhone Air (`b9dca34c`)
- **desktop**: add remote desktop v2 architecture and protocol spec (`682b2f37`)
- **rules**: add similar-issue audit rule to AGENTS.md (`48003ffc`)
- **rules**: remove stale apps/mobile refs, add check-native and verify-wails purego notes (`7c7777c5`)
- **rules**: scope UI regression screenshots to changed parts (`b4c5ffc3`)
- **design**: define Scheme B fullscreen Stage and unified card specs (`6cb66480`)
- **rules**: split workspace rules into scoped references and add UI gallery gate (`ae7e9970`)
- **design**: slim DESIGN.md to cross-page rules (`c2be7fdf`)
- add iOS device reinstall rule to AGENTS.md (`9db94e36`)
- **agents**: require rebuilding and reinstalling after merging to main (`eee60486`)

### Maintenance
- **archcheck**: add automated architecture guard suite and check-arch make target (`86cb4f25`)
- remove non-directive comments across codebase (`db5425eb`)
- **web**: rebuild embedded web dist after project sync merge (`159f2bf0`)
- **hub**: observe concurrent bound-node desktop turns deterministically (`9db8372c`)
- **web**: rebuild embedded web dist (`598a15d1`)
- **update**: compare symlink-resolved target path in graceful drain test (`a3225b6a`)
- **web**: rebuild internal/web/dist for projects settings UI (`57a58977`)
- **regress**: seed realistic worktree/ripple fixtures and fix iOS agent-device deep-link open (`7b9e6edd`)
- **web**: rebuild embedded web dist (`4c96ef80`)
- **regress**: pin canonical iOS/iPadOS simulators and warn on multi-boot (`b6dab886`)
- **web**: refresh embedded dist bundle for SSE resync (`c24a8c06`)
- **web**: refresh embedded dist bundle assets after merge (`afae73f9`)
- **integration**: pass expected token to ClearInvalidPushToken for push CAS (`66288731`)
- **web**: rebuild web dist index after Stage route updates (`e4046818`)
- **integration**: wire Round 3 cluster witness observations and test-only loopback download opt-ins (`de57fda7`)
- **stress**: add standalone load, stress, chaos, leak, and micro-benchmark suite (`eecc49e5`)
- **integration**: authenticate /api/local-node desktop test and relax bot-host echo timeout under -race (`55cce3ad`)
- **web**: rebuild embedded dist for hash regression routing (`238089fb`)
- **regress**: add isolated sandbox seeder, parallel UI regression orchestrator, and docs (`02856df2`)
- fix app-wails symlink, add Linux purego Wails verification, and reorder CI steps (`a0319f6c`)
- add fast regression targets, Android fastRelease, worktree bootstrap, and CI checks (`903152b0`)
- **hub**: stabilize concurrent overlap barrier and WS remote node tests under -race (`47d2e54b`)
- speed up Go tests, add nativecheck static gates, and support PEBBLE_WEB_DIST_DIR (`4eeea431`)
- **mobile**: remove archived apps/mobile directory and stale references (`407305ac`)
- **web**: refresh embedded dist index.html after i18n key sorting (`24a7c48c`)
- **wails**: expand headless regression tests and add verify-wails.sh (`b5c5c528`)
- **web**: wire npm test script and add pure-logic lib unit tests (`87d1448e`)
- **settings**: flatten settings sections across Web, Apple, and Android (`8a6ddede`)
- **defaults**: disable auto-rotation, passive cache profiling, and background memory LLM tasks by default (`098ec65d`)
- **web**: rebuild embedded dist for narrow header wrap fix (`cd7c0a52`)
- **web**: rebuild embedded dist for memory overflow fix (`07637572`)
- **web**: rebuild embedded dist for native memory ui (`a1436f09`)
- snapshot refactor_bot_sidebar_tabs stage tabs (`853039eb`)
- **release**: add multi-platform release pipeline, GitHub Actions, and runbook (`217f00c4`)
- add MIT license and update GitHub repo links to jarvisluk/pebble (`88e2a78a`)
- **approval**: remove colored border highlight from approval cards (`99eb5759`)
- **branding**: strengthen merge-rollback guard tests and 30s validate timeout (`ea3a701f`)
- **ui**: align macOS sidebar selection pill and share wide sidebar layout to iPad and Android (`9ac9c9ca`)
- **macos**: use neutral rounded sidebar selection instead of system blue highlight (`4a74d559`)
- **apple**: adopt iMessage-style floating sidebar, seamless macOS titlebar, and neutral shared folder badge (`2a508781`)
- **onboarding**: center full-screen unbox card horizontally (`6ad28f5a`)
- **ui**: adopt 7-color ceramic glaze palette for bot avatars (`63c7e670`)
- **web**: rebuild dist for settings tabs and unsaved guard (`4b3379dc`)
- **web**: rebuild dist for standard semantic colors (`3dc38791`)
- **ui**: standardize semantic status colors across all clients (`d542828d`)
- **web**: rebuild dist after removing app accent (`73e4c5b6`)
- **web**: rebuild dist for pebble avatar (`d20a7b9b`)
- **web**: rebuild dist for reply metadata (`c1e9f252`)
- **web**: flatten settings list rows into hairline-separated rows (`0d38aae9`)
- raise dark mode contrast and widen traffic-light gap (`4e15fc64`)
- initial commit (`9061b43f`)
