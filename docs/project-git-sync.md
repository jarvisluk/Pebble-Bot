# Pebble Project Git History Sync

Pebble Project Git History Sync (`internal/project`) synchronizes Git branch/tag history (and optional Shadow WIP snapshots) across Pebble's Hub and remote device nodes while preserving every machine's existing `origin` remote and never clobbering uncommitted local work.

This document is the canonical contract shared across the Go Hub, remote Node Agent, CLI / `pebbleapi`, and Web / Apple / Android clients.

---

## 1. Architecture & Core Invariants

### Dual Transport Modes
1. **Hub Self-Hosted Bare Mirror (`relay.mode = "hub_mirror"`, default)**
   - Bare repository stored at `<stateDir>/mirrors/<projectId>.git`.
   - Served over Pebble's authenticated Git Smart HTTP v2 endpoint `/api/git/<projectId>.git/*`.
   - Remote nodes already maintain an authenticated loopback reverse proxy (`http://127.0.0.1:<port>`) over Tailcat, Tailscale, or direct HTTP; native `git` subprocesses talk directly to `<loopbackBaseURL>/api/git/<projectId>.git` using ephemeral `Authorization: Bearer <token>` headers injected via `GIT_CONFIG_COUNT` (never persisted to `.git/config` and never exposed in process arguments).
2. **External Git Relay (`relay.mode = "external"`)**
   - User-provided Gitea, Forgejo, GitLab, bare SSH, or HTTP Git server (`relay.url`).
   - Optional `relay.refNamespace` fallback (e.g. `"refs/heads/pebble"`) for hosts that disallow custom top-level `refs/nodes/*` refs.
   - Optional `relay.credEnvVar` (environment variable name, e.g. `"GITEA_TOKEN"`), injected ephemerally via `GIT_ASKPASS` reading from subprocess env vars; otherwise uses local SSH agent / Git credential helper.

### Ref Namespace Isolation & Upstream Coexistence
- **Never overwrite `origin`**: Pebble sync always configures a dedicated remote (`pebble` by default; `"origin"` is forbidden by `ValidateRemoteName`).
- **Per-node isolated push namespaces**:
  - Push refspecs: `+refs/heads/*:<refNamespace>/<nodeId>/heads/*`, `+refs/tags/*:<refNamespace>/<nodeId>/tags/*` (with `--prune`), plus optional `+refs/pebble/wip/*:<refNamespace>/<nodeId>/wip/*` when `shadowWip` is enabled.
  - Because every node owns its own `<refNamespace>/<nodeId>/*` subtree, amend/rebase force-pushes never conflict with peer nodes.
- **Read-only upstream mirror**:
  - Hub mirrors `upstream.url` into `remote.upstream` (`remote.upstream.pushurl = no_push`) fetching `+refs/heads/*:refs/upstream/heads/*` and `+refs/tags/*:refs/upstream/tags/*` (`--prune --no-tags`).
  - Hub **never** auto-pushes to upstream.
  - `SmartHTTPHandler` strictly rejects any push attempting to mutate `refs/upstream` or `refs/upstream/*` (case-insensitive check for APFS/NTFS safety), even for admin principals.
- **Non-destructive node fetch**:
  - Nodes fetch peer refs into `+refs/nodes/*:refs/remotes/pebble/*` with negative refspec `^<refNamespace>/<selfNodeId>/*` (skipping self) and upstream refs into `+refs/upstream/*:refs/remotes/pebble-upstream/*`.
  - Local branches and working trees are untouched by default (`autoFastForward = "off"`).
- **Non-invasive safety guards**:
  - Read-only commands pass `GIT_OPTIONAL_LOCKS=0`.
  - All git invocations pass `-c core.quotepath=false -c core.hooksPath=<os.DevNull> -c core.fsmonitor=false -c protocol.ext.allow=never` and `GIT_TERMINAL_PROMPT=0` (and `git diff` passes `--no-ext-diff --no-textconv`).
  - Active locks or interactive Git ops (`index.lock`, `rebase-merge`, `rebase-apply`, `MERGE_HEAD`, `CHERRY_PICK_HEAD`, `REVERT_HEAD`, `BISECT_LOG`, `packed-refs.lock`, `shallow.lock`) cause push/fetch to return a clean `{deferred: true, busyOp}` state instead of failing or contending.
  - Root commit verification (`VerifyRootCommit`) prevents unrelated repositories from colliding under the same project ID.

---

## 2. Config JSON Schema (`config/bots.json` & Portable Sync)

### 2.1 `HubConfig.Projects` (`internal/config/config.go`)

`internal/config` embeds/aliases `project.ProjectConfig` directly (`Projects []project.ProjectConfig` with JSON tag `json:"projects,omitempty"`):

```json
{
  "projects": [
    {
      "id": "pebble-app",
      "name": "Pebble App",
      "description": "Cross-platform assistant runtime",
      "defaultBranch": "main",
      "rootCommit": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
      "canonicalOrigin": "github.com/org/pebble-app",
      "relay": {
        "mode": "hub_mirror",
        "url": "",
        "refNamespace": "refs/nodes",
        "credEnvVar": ""
      },
      "upstream": {
        "url": "https://github.com/org/pebble-app.git",
        "mirrorFetch": true,
        "intervalSec": 300,
        "credEnvVar": "GITHUB_TOKEN"
      },
      "sync": {
        "autoPush": true,
        "autoFetch": true,
        "intervalSec": 60,
        "shadowWip": false,
        "autoFastForward": "off"
      },
      "createdAt": "2026-12-03T00:00:00Z",
      "updatedAt": "2026-12-03T00:00:00Z"
    }
  ]
}
```

Field rules:
- `id`: required slug `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`, no `..`, no trailing `.`, no `.git` / `.lock` suffix.
- `relay.mode`: `"hub_mirror"` (default) | `"external"`.
- `relay.url`: required when `mode == "external"`; must pass `ValidateRemoteURL` (no embedded HTTP credentials, no `ext::`/`fd::` remote helpers).
- `relay.refNamespace`: default `"refs/nodes"`; must start with `"refs/"`, cannot overlap `"refs/upstream"` or bare `"refs/heads"` / `"refs/tags"` / `"refs/remotes"`. Scoped branch prefixes such as `"refs/heads/pebble"` are allowed for external relays.
- `relay.credEnvVar` / `upstream.credEnvVar`: optional uppercase env var identifier (`^[A-Z_][A-Z0-9_]{0,127}$`). Plaintext secrets are forbidden.
- `sync.autoFastForward`: `"off"` (default) | `"non_current"` | `"clean_current"`.
- `sync.shadowWip`: `false` (default). When `true`, snapshots only tracked modified files (`git add -u` into a temp `GIT_INDEX_FILE`) while excluding sensitive paths (`.env`, `.env.*`, `.pebble/`, `config/bots.json`, `opencode.json`, `.agents/mcp_config.json`, `.pi/mcp.json`, `*.pem`, `*.key`, `id_rsa`, `id_ed25519`, `.npmrc`, `.netrc`, etc.).

### 2.2 `NodeWorkspaceConfig` & `NodeWorkspace` Extensions

Extended in both `internal/config.NodeWorkspaceConfig` and `internal/node.NodeWorkspace` (and advertised in `WSHelloPayload.Workspaces` / `PollRequest.Workspaces`):

```json
{
  "id": "ws-pebble",
  "name": "pebble-app",
  "path": "/Users/alice/code/pebble-app",
  "isGit": true,
  "defaultBranch": "main",
  "projectId": "pebble-app",
  "syncEnabled": true,
  "autoFastForward": "",
  "shadowWip": null,
  "rootCommit": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
  "canonicalOrigin": "github.com/org/pebble-app"
}
```

- `projectId`: bound project slug (empty when unbound).
- `syncEnabled`: optional `*bool` (default `true` when `projectId != ""`).
- `autoFastForward`: optional per-node override (`""` inherits `project.sync.autoFastForward`).
- `shadowWip`: optional `*bool` per-node override (`null` inherits `project.sync.shadowWip`).
- `rootCommit` / `canonicalOrigin`: probed repository identity used by Hub and UI to suggest matching projects automatically.

### 2.3 Portable Sync (`internal/config/portable.go`)

- `PortableBundle` includes `Projects []project.ProjectConfig` (omitting any machine-local mount paths, which live per-node in `NodeConfig.Workspaces`).
- Because `ProjectConfig` stores only env var *names* (`credEnvVar`) and credential-free URLs, projects are portable by design; `ApplyPortable` merges by `id` while preserving local `${VAR}` references and mutating `bots.json` strictly via `config.UpdateRaw`.

---

## 3. HTTP API Contract

All JSON endpoints follow existing Pebble conventions (`Content-Type: application/json`, structured errors `{"error": "...", "code": "..."}`).

### 3.1 Project Management & Inspection

| Method & Route | Purpose |
|---|---|
| `GET /api/projects` | List all configured projects with mounted nodes and latest mirror summary |
| `POST /api/projects` | Register a new project (optionally cloning/ensuring bare mirror or attaching an initial local/node workspace) |
| `GET /api/projects/{id}` | Get full project config, mounted nodes across Hub + connected nodes, and mirror status |
| `PATCH /api/projects/{id}` | Update project metadata, relay config, upstream config, or sync policy |
| `DELETE /api/projects/{id}` | Remove project registration (query `?deleteMirror=true` also deletes bare mirror on disk) |
| `POST /api/projects/{id}/attach` | Bind an existing Hub directory or remote node workspace to project `{id}` (verifies `rootCommit`, configures `pebble` remote) |
| `POST /api/projects/{id}/checkout` | Clone/checkout project `{id}` onto Hub or a target remote node (`origin` = upstream, `pebble` = relay, optional `fromRef`) |
| `POST /api/projects/{id}/sync` | Trigger immediate sync (upstream mirror fetch and/or push+fetch across specified or all online mounted nodes) |
| `GET /api/projects/{id}/status` | Detailed offline-capable mirror inspection (`project.MirrorStatus`: upstream refs, per-node branches/tags/WIP, ahead/behind/diverged comparisons) |
| `GET /api/projects/{id}/log` | Commit history for a ref in the mirror (`?ref=<fullRef>&limit=20`) -> `{"projectId", "ref", "commits": [project.CommitInfo]}` |
| `GET /api/projects/{id}/diff` | Changed files and bounded unified diff between two mirror refs (`?from=<ref>&to=<ref>&maxBytes=2097152`) -> `project.DiffResult` |

#### Key Request / Response Payloads

**`GET /api/projects` response:**
```json
{
  "projects": [
    {
      "config": { "...": "project.ProjectConfig" },
      "mounts": [
        {
          "nodeId": "macbook-pro",
          "nodeName": "MacBook Pro",
          "online": true,
          "workspaceId": "ws-pebble",
          "path": "/Users/alice/code/pebble-app",
          "currentBranch": "feat/sync",
          "dirty": false,
          "syncEnabled": true,
          "lastSyncAt": "2026-12-03T00:05:00Z",
          "lastError": ""
        }
      ],
      "mirror": { "...": "project.MirrorStatus" }
    }
  ]
}
```

**`POST /api/projects` request:**
```json
{
  "id": "pebble-app",
  "name": "Pebble App",
  "description": "",
  "relay": { "mode": "hub_mirror", "url": "", "refNamespace": "refs/nodes", "credEnvVar": "" },
  "upstream": { "url": "https://github.com/org/pebble-app.git", "mirrorFetch": true, "intervalSec": 300, "credEnvVar": "GITHUB_TOKEN" },
  "sync": { "autoPush": true, "autoFetch": true, "intervalSec": 60, "shadowWip": false, "autoFastForward": "off" },
  "initialMount": { "nodeId": "local", "workspaceId": "", "path": "/Users/alice/code/pebble-app" }
}
```
Response: `201 Created` with single project view `{ "config": ..., "mounts": [...], "mirror": ... }`.

**`POST /api/projects/{id}/attach` request:**
```json
{
  "nodeId": "macbook-pro",
  "workspaceId": "ws-pebble",
  "path": "/Users/alice/code/pebble-app",
  "syncEnabled": true,
  "autoFastForward": "",
  "shadowWip": null
}
```
Behavior: probes the target repo (`ProbeRepo` / RPC `project_probe`), verifies `rootCommit` against the project (setting `project.rootCommit` if previously unset, returning `409 Conflict` with `code: "root_commit_mismatch"` on mismatch), runs `EnsureSyncRemote` (never touching `origin`), persists binding, and triggers an initial sync.

**`POST /api/projects/{id}/checkout` request:**
```json
{
  "nodeId": "linux-box",
  "targetDir": "/home/alice/code/pebble-app",
  "workspaceName": "pebble-app",
  "fromRef": "refs/nodes/macbook-pro/heads/feat/sync",
  "branch": "feat/sync",
  "allowUpstream": true,
  "registerWorkspace": true
}
```
Response: `200 OK` with `project.CheckoutResult` plus optional `workspaceId` if registered.

**`POST /api/projects/{id}/sync` request:**
```json
{
  "nodeIds": [],
  "direction": "both",
  "fetchUpstream": true,
  "autoFastForward": ""
}
```
- `direction`: `"both"` (default) | `"push"` | `"fetch"`.
- Empty `nodeIds` targets Hub local mount (if any) and all online mounted nodes.
Response: `200 OK`:
```json
{
  "projectId": "pebble-app",
  "upstream": { "...": "project.UpstreamFetchResult (omitted if skipped)" },
  "nodes": [
    {
      "nodeId": "macbook-pro",
      "ok": true,
      "push": { "...": "project.PushResult" },
      "fetch": { "...": "project.FetchResult" },
      "error": ""
    }
  ]
}
```

### 3.2 Git Smart HTTP v2 Endpoint (`/api/git/{id}.git/*`)

Served by `project.SmartHTTPHandler`:
- `GET  /api/git/{id}.git/info/refs?service=git-upload-pack`
- `GET  /api/git/{id}.git/info/refs?service=git-receive-pack`
- `POST /api/git/{id}.git/git-upload-pack`
- `POST /api/git/{id}.git/git-receive-pack`

Headers & Behavior:
- Honors sanitized `Git-Protocol: version=2` header (`GIT_PROTOCOL=version=2`).
- Supports raw and `Content-Encoding: gzip` request bodies with a hard size cap (`DefaultMaxHTTPBodyBytes = 256 MiB`; returns `413 Request Entity Too Large` on overflow).
- Enforces `SmartHTTPAuth` namespace isolation in Go before invoking `git receive-pack`:
  - Device token (`principalDevice`): `AuthorizedNodeID` is resolved strictly from the token's bound `NodeID` (or `Registry.NodeIDForToken(tokenID)`). Unbound device tokens are rejected with `403`. Every pushed/deleted ref MUST match `<refNamespace>/<AuthorizedNodeID>/*`.
  - Admin token (`principalAdmin`): `AuthorizedNodeID = ""`, allowed to push to any non-upstream ref.
  - Any ref targeting `refs/upstream` or `refs/upstream/*` (case-insensitive) is unconditionally rejected with `403 Forbidden` (`code: "ref_forbidden"`).
- On successful `git-receive-pack`, `SmartHTTPHandler.OnPush(projectID, nodeID, updatedRefs)` fires, causing Hub to broadcast WS `project_sync_notify` to other online nodes mounted on `projectID` and emit SSE `project_synced`.

### 3.3 SSE Events (`GET /api/events`)

- `projects_changed`: `{ "projectId": "...", "action": "created|updated|deleted|attached|checked_out" }`
- `project_synced`: `{ "projectId": "...", "source": "node|upstream", "nodeId": "...", "updatedRefs": [...], "updatedAt": "..." }`

---

## 4. WebSocket Protocol, RPC Actions & Capabilities

### 4.1 Protocol Capabilities (`internal/protocol/protocol.go`)
- Server capability: `CapProjects = "projects"` (advertised in `GET /api/meta` and `GET /api/bots`).
- Node capability: `CapNodeProjectSync = "node.project_sync"` (advertised in `WSHelloPayload.Capabilities` and `PollRequest.Capabilities`).

### 4.2 WebSocket Frames (`/api/nodes/ws`, `internal/node/ws.go`)

| Direction | Frame `type` | Payload JSON |
|---|---|---|
| Hub -> Node | `project_sync_notify` | `{"projectId": "pebble-app", "sourceNodeId": "macbook-pro", "source": "node\|upstream", "refNamespace": "refs/nodes", "relayMode": "hub_mirror\|external", "relayUrl": "", "updatedRefs": ["refs/nodes/macbook-pro/heads/main"], "ts": 1764720000}` |
| Node -> Hub | `project_sync_pushed` | `{"projectId": "pebble-app", "nodeId": "macbook-pro", "workspaceId": "ws-pebble", "refsDigest": "<sha256>", "pushedRefs": ["refs/nodes/macbook-pro/heads/main"], "wipRef": "", "rootCommit": "<sha>", "ts": 1764720000}` |

Notes:
- When using `relay.mode == "hub_mirror"`, `OnPush` in Hub's `SmartHTTPHandler` triggers `project_sync_notify` automatically; `project_sync_pushed` is especially important for `relay.mode == "external"` so peer nodes fetch immediately after an external push without waiting for the next polling interval.
- Hub ignores self-echoes (never sends `project_sync_notify` back to `sourceNodeId`).
- Receiving `project_sync_notify` on a node schedules a debounced `FetchNodeRefs` for any local workspace bound to `projectId` with `syncEnabled != false`.

### 4.3 Node RPC Actions (`POST /api/nodes/{id}/call` & WS `rpc_call`)

All four actions require `node.PermFiles` (enforced on both Hub `Registry.Call` and Node `Agent.execute`), and operate strictly via `internal/project` helpers with `-c core.hooksPath=<os.DevNull> -c core.fsmonitor=false -c protocol.ext.allow=never`.

| Action | Request Args JSON | Result Data JSON |
|---|---|---|
| `project_probe` | `{"workspaceId": "ws-1", "path": ""}` | `project.RepoProbe` |
| `project_attach` | `{"projectId": "pebble-app", "workspaceId": "ws-1", "path": "", "remoteName": "pebble", "relayMode": "hub_mirror", "relayUrl": "", "refNamespace": "refs/nodes", "expectedRoot": ""}` | `{"attached": true, "probe": project.RepoProbe, "workspaceId": "..."}` |
| `project_sync` | `{"projectId": "pebble-app", "workspaceId": "ws-1", "path": "", "direction": "both\|push\|fetch", "relayMode": "hub_mirror\|external", "relayUrl": "", "refNamespace": "refs/nodes", "credEnvVar": "", "shadowWip": false, "autoFastForward": "off", "expectedRoot": ""}` | `{"push": project.PushResult, "fetch": project.FetchResult}` |
| `project_checkout` | `{"projectId": "pebble-app", "targetDir": "/path/to/dir", "workspaceName": "", "upstreamUrl": "", "upstreamCredEnv": "", "allowUpstream": true, "relayMode": "hub_mirror\|external", "relayUrl": "", "refNamespace": "refs/nodes", "relayCredEnv": "", "fromRef": "", "branch": "", "expectedRoot": "", "registerWorkspace": true}` | `{"checkout": project.CheckoutResult, "workspaceId": "..."}` |

Security note on `relayMode == "hub_mirror"` in node RPCs:
- The node computes the Smart HTTP URL locally from its own authenticated loopback proxy (`a.baseURL + "/api/git/" + projectID + ".git"`) and injects its own `a.token` ephemerally via `BearerToken` (`GIT_CONFIG_COUNT`). The Hub NEVER ships tokens in RPC arguments, and the node NEVER writes `a.token` into `.git/config`.

---

## 5. CLI & Task / Ripple Integration

### 5.1 `pebble project` Subcommands (`internal/cli/cmd_project.go`)

```text
pebble project list
pebble project get      --id <projectId>
pebble project create   --id <projectId> [--name <name>] [--upstream-url <url>] [--upstream-cred-env <VAR>]
                        [--relay-mode hub_mirror|external] [--relay-url <url>] [--ref-namespace <ns>]
                        [--relay-cred-env <VAR>] [--interval <sec>] [--auto-ff off|non_current|clean_current]
                        [--shadow-wip] [--attach-path <dir>] [--attach-node <nodeId>]
pebble project update   --id <projectId> [--name ...] [--upstream-url ...] [--auto-ff ...] [--shadow-wip=true|false] ...
pebble project delete   --id <projectId> [--delete-mirror]
pebble project attach   --id <projectId> [--node <nodeId>] [--workspace-id <wsId>] [--path <dir>]
pebble project checkout --id <projectId> --dir <targetDir> [--node <nodeId>] [--from-ref <ref>] [--branch <name>] [--no-upstream]
pebble project sync     --id <projectId> [--node <nodeId>] [--direction both|push|fetch] [--no-upstream] [--auto-ff <mode>]
pebble project status   --id <projectId>
pebble project log      --id <projectId> --ref <ref> [--limit 20]
pebble project diff     --id <projectId> --from <ref> --to <ref> [--max-bytes 2097152]
pebble project context  [--id <projectId>] [--node <nodeId>] [--workspace-id <wsId>] [--path <dir>] [--ref <ref>] [--max-chars N] [--format markdown|json]
```

### 5.2 `pebble task spawn` & `pebble ripple add` Extensions

- `pebble task spawn`: `--project <projectId>`, `--from-ref <ref>`, `--branch <name>`, and `--include-dirty` (default `false` — clean `HEAD`) flags (`TaskSpawnRequest.ProjectID`, `FromRef`, `Branch`, `IncludeDirty`). External Git repositories on both `local` and remote nodes auto-default to isolated `worktree` mode with readable `pebble/<slug>-<id>` branches; default `pebble task land` commits onto the task's preserved branch (leaving the project root untouched unless `--land-to-main` is explicitly passed) and triggers best-effort mirror push.
- `pebble ripple start` / `pebble ripple add`: on both `local` and remote Git repositories, `ripple start` auto-creates a readable `pebble/<slug>-<id>` integration branch + target worktree (unless `--target-branch` or `--land-to-main` is passed), and `ripple add` runs workers in isolated worktrees starting from clean `HEAD` (supporting `--project`, `--from-ref`, `--branch`, `--include-dirty`).
- When `--project` and/or `--from-ref` are specified:
  - Hub resolves the mounted workspace on the target device (`local` or remote `deviceId`), runs a quick fetch on the target repo if `fromRef` is not yet resolved locally, and starts the isolated `worktree` natively on that device from the resolved commit SHA (`refs/remotes/pebble/<node>/heads/<branch>` or `refs/remotes/pebble-upstream/heads/<branch>`).
- `doc_sync_test.go` checklist: add `"project"` to `APICommandGroups()` and document `pebble project` in `internal/cli/cli.go` `usageText()`, `internal/config/workspace.go` `PlatformInstructionsText()`, and `internal/config/skills/pebble-setup/SKILL.md`.

### 5.3 `pebbleapi` Capabilities (`internal/pebbleapi/policy.go`)

- `CapProjectRead` (`"project.read"`): `list`, `get`, `status`, `log`, `diff`
- `CapProjectSync` (`"project.sync"`): `sync`
- `CapProjectRegister` (`"project.register"`): `create`, `attach` (safe `hub_mirror` subset allowed for coordinator bots)
- `CapProjectAdmin` (`"project.admin"`): `update`, `delete`, `checkout`

---

## 6. Security & Authorization Matrix

| Operation / Route | `principalAdmin` (Master `apiToken` / Local UI) | `principalDevice` (Scoped Node Device Token) | `principalScoped` (Bot / Task `pbl_s_` Token) | `principalScoped` (`role=computer_use`) |
|---|---|---|---|---|
| `GET /api/projects`, `GET /api/projects/{id}`, `GET .../status`, `GET .../log`, `GET .../diff` | Allow | Deny (unless `*`/`api`/`hub` scope) | **Allow** (`CapProjectRead`) | **Deny (403)** |
| `POST /api/projects/{id}/sync` | Allow | Deny (unless `*`/`api`/`hub` scope) | **Allow** (`CapProjectSync`) | **Deny (403)** |
| `POST /api/projects`, `POST /api/projects/{id}/attach` | **Allow** | Deny | **Coordinator only (`TaskID == ""`)** in safe mode (`hub_mirror`, no `credEnvVar`/`file://`/`clean_current`, subject to `AllowedProjects`, auto-dedup); **Sub-bot Deny (403)** | **Deny (403)** |
| `PATCH /api/projects/{id}`, `DELETE /api/projects/{id}`, `POST /api/projects/{id}/checkout` | **Allow** | Deny | **Deny (403)** | **Deny (403)** |
| `GET /api/git/{id}.git/info/refs?service=git-upload-pack`, `POST .../git-upload-pack` | Allow | **Allow** (scopes `node`, `nodes`, `node:ws`, `node:agent`, `agent`, `*`) | **Deny (403)** | **Deny (403)** |
| `GET /api/git/{id}.git/info/refs?service=git-receive-pack`, `POST .../git-receive-pack` | Allow (all non-`refs/upstream/*` refs) | **Allow ONLY** `<refNamespace>/<boundNodeID>/*` (403 if unbound or out-of-namespace; NEVER `refs/upstream/*`) | **Deny (403)** | **Deny (403)** |
| `POST /api/nodes/{id}/call` with `project_*` | Allow (requires node `PermFiles`) | Deny | **Allow `project_probe` / `project_sync` only**; deny `project_attach` / `project_checkout` | **Deny (403)** |
| `POST /api/nodes/{id}/call` with `worktree_*` | Allow (internal Hub RPC; requires node `PermAgent`) | **Deny (403)** | **Deny (403)** (must use `/api/tasks/*`, `/api/ripples/*`, `/api/worktrees/*`) | **Deny (403)** |

### Credential Hygiene Checklist
1. Never persist bearer tokens, PATs, or passwords into `.git/config`, bare mirror configs, `bots.json`, or `portable.json`.
2. Reject HTTP(S) URLs containing `userinfo@` (`ValidateRemoteURL`).
3. Reject `ext::` / `fd::` remote helper URLs and enforce `-c protocol.ext.allow=never -c core.hooksPath=<os.DevNull> -c core.fsmonitor=false` on every Git subprocess (plus `--no-ext-diff --no-textconv` on `git diff`).
4. Inject `BearerToken` solely via `GIT_CONFIG_COUNT` env vars and `CredEnvVar` solely via `0700` ephemeral `GIT_ASKPASS` scripts reading secrets from subprocess env vars, immediately cleaned up on command exit.
5. Redact active secrets from any Git error messages before returning or logging them.

---

## 7. Structured Error Codes (`internal/project`)

Clients and Hub handlers map `project.ErrorCode(err)` to localized UI copy:

- `invalid_project_id`, `invalid_node_id`, `invalid_ref_namespace`, `invalid_ref`, `invalid_remote_url`, `invalid_remote_name`, `invalid_cred_env_var`, `invalid_project_config`
- `mirror_not_found`, `root_commit_mismatch`, `ref_forbidden`, `write_forbidden`
- `repo_busy`, `not_git_repo`, `payload_too_large`, `invalid_git_request`
- `upstream_sync_failed`, `checkout_failed`, `git_command_failed`

---

## 8. Mode 1 Multi-Device Collaboration Enhancements

Mode 1 collaboration aligns human developers, external coding agents (Claude Code, Codex, Cursor, etc.), and Pebble Bots working concurrently across multiple devices on the same Git repository.

### 8.1 Coexistence Invariants (Human + External Agent + Pebble Bot)
- **Main worktree ownership**: The primary checkout directory on each device is owned by the human developer and any local external coding agent. Pebble never resets, checks out, or clobbers a dirty working tree.
- **Isolated Bot worktrees**: Pebble Bots execute in dedicated `git worktree` checkouts on readable `pebble/<slug>-<id>` branches, leaving the main worktree untouched unless the user explicitly lands changes.
- **Lock & active-op safety**: All read-only probes and sync commands run with `GIT_OPTIONAL_LOCKS=0`, `-c core.hooksPath=<os.DevNull>`, `-c core.fsmonitor=false`, and `-c protocol.ext.allow=never`, and yield cleanly whenever `IsRepoBusy` detects `index.lock`, `rebase`, `merge`, `cherry_pick`, `revert`, `bisect`, `packed_refs_lock`, or `shallow_lock`.
- **Observable skip & busy diagnostics**: Node agents track `lastSkippedFF`, `lastBusyOp`, `lastFetchAt`, `lastPushAt`, and `lastWIPDigest` per workspace (exposed via `Agent.WorkspaceSyncDiagnostics()`) so skipped fast-forwards on dirty trees and deferred lock operations are visible rather than silently swallowed.

### 8.2 Cross-Device Bot Handoff Flush (`push -> fetch`)
- Before handing a task or session from Device A to Device B, the Hub orchestrates a bounded `push -> fetch` handshake: flushing Device A's latest refs/WIP snapshot to the relay mirror and fetching into Device B before starting or resuming the target worktree.
- This guarantees the receiving Bot starts from the latest committed or Shadow WIP state without waiting for background polling intervals.

### 8.3 Fast WIP Change Detection & Untracked File Snapshots
- When `shadowWip` is enabled, the node sync loop runs a throttled working-tree digest check (`computeNodeWIPDigest`, default every `5s`, skipped when `IsRepoBusy`) using `git status --porcelain=v1` plus file stat metadata.
- Uncommitted edits trigger the same debounced push path (`3s` default) as new commits, syncing WIP across devices within seconds instead of waiting for the full `reconcileInterval` (`60s–300s`).
- Shadow WIP snapshots cover both modified tracked files and non-ignored untracked files while strictly enforcing sensitive-path exclusions (`.env*`, keys, `.pebble/`, credentials) and per-file/total size caps so large binaries or secrets are never pushed.

### 8.4 Worktree Auto-Alignment & Divergence Visibility
- Isolated Bot worktrees can auto-align to the latest mesh peer ref when clean and fast-forwardable; when local commits and peer refs diverge, Pebble surfaces the divergence explicitly rather than force-rewriting history or silently discarding commits.

### 8.5 Multi-Host `backupPeers` Relay Roadmap / Failover
- In multi-host mesh deployments, projects support configuring backup relay peers (`backupPeers`) alongside the primary Hub mirror so nodes can fail over or catch up through an available mesh peer when the primary Hub is temporarily offline, converging back to the primary mirror once connectivity is restored.

> Related: [Pebble Bot Official Site](https://jarvisluk.github.io/Pebble-Bot/) · [中文官网](https://jarvisluk.github.io/Pebble-Bot/zh/) · [README](../README.md)
