# Pebble Post-Quantum Vault Architecture & Product Specification

> **Status**: Authoritative Architecture & Product Specification (Locked Decisions)
> **Scope**: `internal/vault`, `internal/state`, `internal/hub`, `internal/channel`, `internal/mcp`, `internal/pebbleapi`, `internal/cli`, `web/`, `apps/apple/`, and `apps/android/`.
> **Normative Alignment**: Follows [AGENTS.md](../AGENTS.md), [DESIGN.md](../DESIGN.md), [Peer Capability Mesh](peer-capability-mesh.md), [Orchestration, Harness Contract & Context Isolation](rules/orchestration-and-context.md), [Cross-Machine Sync, Remote Desktop & Package Discipline](rules/distributed-and-desktop.md), and [Native Clients Discipline](rules/native-clients.md).

---

## 1. Executive Summary & Design Thesis

Pebble's existing `internal/secretstore` and `request_secret` (`internal/hub/secrets.go`) provide an ephemeral, zero-plaintext-in-context secret delivery pipeline (`0600` TTL files, one-time `pbl_sec_*` references, `RedactWriter` stdout/stderr scrubbing, and interactive `SecretRequestCard`). However, because credentials were never persisted:

1. Unattended `Routine` runs failed immediately (`interactive_secret_unavailable`) whenever a login, SSH key, or API token was required.
2. Users had to re-enter credentials across sessions and devices, or rely on an external `op` CLI installed on a single machine.
3. Standalone external agents running on the same host (Claude Code, Codex, OpenCode, Cursor, Antigravity, or terminal scripts outside Pebble) could not share a unified, zero-plaintext credential store.

**Pebble Vault (`internal/vault`)** upgrades Pebble with a **local-first, passwordless auto-unlocking, post-quantum hardened, Mesh-synchronized credential vault** designed for both humans and AI agents (internal Pebble Bots and external host agents) while preserving Pebble's strict zero-plaintext-in-LLM-context invariant.

---

## 2. Locked Product Decisions

### 2.1 Four First-Class Credential Categories

All credentials share a unified `VaultItem` envelope (searchable cleartext index metadata + independently encrypted secret payload) covering four concrete shapes:

| Kind / Subkind | Cleartext Index Metadata | Encrypted Secret Payload | Runtime Agent Injection |
|---|---|---|---|
| **System Key · Host / Sudo Password** (`system_key` / `os_password`) | `id`, `title`, `targetNodeId` (optional device binding, e.g., `predator`, `mac-mini`, or empty for all), `username`, `tags` | `password`, `note` | Injected via `0600` TTL file or controlled stdin pipe (`pebble vault sudo`); automatically matched by target `nodeId` during remote/local execution |
| **System Key · API / Environment** (`system_key` / `api_env`) | `id`, `title`, `envKeys` (key names only, supporting **both** a single `KEY` and a multi-key `.env` bundle), `targetNodeId`, `tags` | `env` map (`KEY -> SECRET_VALUE`), `note` | Injected directly into child process environment (`pebble vault exec` / `pebble secret exec --vault`) with `secretstore.RedactWriter` scrubbing stdout/stderr |
| **SSH Key** (`ssh_key`) | `id`, `title`, `publicKey`, `fingerprint` (`SHA256:...`), `algorithm` (`ssh-ed25519`, extensible), `host`, `port`, `username`, `tags` | `privateKey` (OpenSSH PEM), `passphrase`, `note` | Local execution prefers an ephemeral in-memory `golang.org/x/crypto/ssh/agent` Unix socket (`SSH_AUTH_SOCK`, zero private-key disk write) with OpenSSH post-quantum KEX preference (`mlkem768x25519-sha256,sntrup761x25519-sha512`); cross-node fallback uses `0600` TTL file. Optional persistent host `~/.pebble/vault-ssh.sock` bridge |
| **Website Login** (`website_login`) | `id`, `title`, `url`, `hosts` (normalized domains), `username`, `hasTotp`, `tags` | `password`, `totpSecret` (`otpauth://` or Base32), `customFields`, `note` | Matched by domain in `request_secret` / `desktop_task` / `pebble vault checkout`; delivers `username`, `password`, and **live-computed 6-digit RFC 6238 TOTP code** via `0600` TTL files |

### 2.2 Frictionless Defaults & Human-Agent Interaction Loops

1. **Passwordless Auto-Unlock (No Master Password Gate)**:
   - Device root keys are automatically generated and persisted in OS-native credential storage (macOS Keychain via `security` / native Keychain bridge, Android Keystore, or `0600` `state/vault-root.json` on headless Linux daemons).
   - Daemons unlock silently on startup so background `Routine` schedules and remote Mesh tasks never stall on manual vault unlock prompts.
2. **Save-by-Default in `SecretRequestCard`**:
   - When an interactive `SecretRequestCard` prompts the user for a new website login, SSH key, API token, or host password, the **"Save to Vault"** checkbox is **checked by default** (omitted for standalone one-time `otp` prompts). Submitting fulfills the live request, persists the item into Vault, and synchronizes it across Mesh peers.
3. **Allow-by-Default (`auto` Approval Policy) with Quiet Attribution**:
   - Newly created or saved vault items default to `autoApprove = true` (`policy = "auto"`), allowing authorized Pebble Bots and enabled local external agents to use them without blocking confirmation cards.
   - Users can toggle `autoApprove = false` (`policy = "confirm"`) or restrict `allowedBots` on high-sensitivity credentials; requests for `confirm` items surface a one-tap approval card (no password re-typing) across Web, macOS menu bar, iOS, iPadOS, and Android.
   - Every silent or confirmed consumption records an attribution receipt (`lastUsedAt`, `lastUsedBy`, `usageCount`, plus a `vault_audit` entry and quiet chat/activity receipt).
4. **Multi-Account Disambiguation & Stale-Password Recovery**:
   - **Multiple domain matches**: If `github.com` has two stored logins and the caller did not specify `username` or `vaultItemId`, Pebble does **not** guess; it surfaces `SecretRequestCard` in **picker mode** listing the matched vault accounts for one-tap selection (with an option to enter another account).
   - **Auth-failure retry breaker**: If the same task re-requests the same credential with `forcePrompt = true` (or repeated failure within a short window), Pebble bypasses silent auto-return, prompts with the existing username prefilled, and updates the existing `VaultItem` in place upon submission.
5. **Human-Viewable, Agent-Opaque**:
   - Authenticated owners can view masked fields, reveal plaintext (`POST /api/vault/items/{id}/reveal`), copy public/private keys or passwords, and view live 30-second TOTP codes with countdown indicators across all clients.
   - Bot scoped tokens (`principalScoped`) and external agent tokens (`principalExternalAgent`) receive `403 Forbidden` on `reveal`, raw export, item mutation, and deletion endpoints.

### 2.3 External (Non-Pebble) Host Agent Support

Standalone agents and scripts on the host OS (`claude`, `codex`, `opencode`, `agy`, Cursor, Playwright scripts) access Pebble Vault without running inside a Pebble Bot session:

- **Dedicated Least-Privilege Token (`~/.pebble/agent-vault.token`)**:
  - Automatically provisioned with `0600` permissions when local external agent access is enabled (enabled by default).
  - Authenticates as `principalExternalAgent`: permitted **only** to list redacted metadata summaries (`GET /api/vault/items` without secrets) and invoke execution/checkout endpoints (`POST /api/vault/checkout`, `pebble vault exec|ssh|sudo|checkout`, `pebble mcp --vault`).
  - Caller attribution automatically records parent process name and working directory (`callerProcess`, `callerCwd`).
- **Three Ergonomic Consumption Interfaces**:
  1. `pebble mcp --vault`: Minimal stdio MCP server exposing only `list_vault_items` and `use_vault_item` / `request_secret` so external coding agents keep lean tool budgets.
  2. `pebble vault` CLI: `list`, `exec`, `ssh`, `sudo`, `checkout`, `generate-ssh`, `import`, `export`, and `install-agent` (writes `~/.agents/skills/pebble-vault/SKILL.md` and prints ready-to-paste MCP config).
  3. Optional persistent `~/.pebble/vault-ssh.sock` SSH agent socket for terminal `git` / `ssh` commands.

---

## 3. Post-Quantum Cryptographic Architecture

Built strictly on **Go 1.27 standard library** (`crypto/mlkem`, `crypto/mldsa`, `crypto/ecdh`, `crypto/hkdf`, `crypto/sha512`) and existing `golang.org/x/crypto` (`chacha20poly1305`, `argon2`, `ssh`) with **zero new external dependencies and zero CGo**:

### 3.1 Local Root Keys & Keyring (`VaultKeyring`)

Each node initializes:
1. **Symmetric Cluster Vault Key (`K_vault`)**: 32-byte (256-bit) CSPRNG key identified by `KeyID` (`vk_<16-hex>`), stored in a multi-key keyring (`map[KeyID][32]byte` with `ActiveKeyID`) so pre-pairing items from multiple devices coexist and decrypt seamlessly after joining a Mesh without destructive re-encryption.
2. **Node Post-Quantum Hybrid KEM Keypair**:
   - Classical `X25519` (`crypto/ecdh.X25519()`) + Post-Quantum **`ML-KEM-1024`** (`crypto/mlkem.GenerateKey1024()`, NIST FIPS 203 Category 5).
   - Public bundle (`X25519Pub || MLKEM1024EncapKey`) is bound to the node's Mesh identity via `mesh.Identity.SignHybrid("pebble-vault-kem-pub-v1", ...)` (`Ed25519 + ML-DSA-65`).

### 3.2 Per-Item Authenticated Encryption (Grover-Resistant)

To maintain **128-bit post-quantum security** against Grover's algorithm:
- Every `VaultItem` mutation generates a fresh 32-byte random `Salt` and 24-byte random `Nonce`.
- Per-item Data Encryption Key (`DEK`, 32 bytes) is derived via **`HKDF-SHA512`**:
  $$\text{DEK} = \text{HKDF-SHA512}(\text{ikm} = K_{\text{vault}}[\text{keyId}], \text{salt} = \text{itemSalt}, \text{info} = \text{"pebble-vault-dek-v1:"} \parallel \text{itemId} \parallel \text{":"} \parallel \text{kind})$$
- Secret payload JSON is encrypted with **`XChaCha20-Poly1305`** (256-bit key, 192-bit nonce, eliminating cross-peer concurrent random nonce collision risk), binding canonical item header metadata (`id`, `kind`, `subkind`, `keyId`, `updatedAt`, `deletedAt`) as `AAD`.

### 3.3 Post-Quantum Mesh Keyring Distribution & Signed Sync

1. **Hybrid KEM Keyring Grant (`VaultKeyGrant`)**:
   - Over an authenticated Mesh connection (already protected by `X25519MLKEM768` TLS 1.3 + `StreamPQCAuth` `ML-DSA-65` attestation), Peer A wraps each missing `(KeyID, K_vault)` for Peer B's verified hybrid KEM public key:
     - `ss_ecdh = X25519(ephemeral_sk, B.X25519Pub)`
     - `(ct_pq, ss_pq) = B.MLKEM1024Pub.Encapsulate()`
     - `wrap_key = HKDF-SHA512(ss_ecdh || ss_pq, salt, "pebble-vault-grant-v1:" || A.PeerID || B.PeerID || KeyID)`
     - Encrypts `K_vault` under `XChaCha20-Poly1305(wrap_key)` and signs the grant transcript with **`mesh.Identity.SignHybrid` (`Ed25519 + ML-DSA-65`)**.
   - Even if relay traffic or database snapshots are recorded today ("Harvest Now, Decrypt Later"), recovering `K_vault` requires breaking **both** `X25519` and `ML-KEM-1024`.
2. **Post-Quantum Signed Sync Records & Tombstones**:
   - Each `VaultItem` carries `updatedAt` (normalized UTC nanosecond timestamp), `deletedAt` (tombstone), `originHost`, `originPeerId`, and `pqSignature` (`Ed25519 + ML-DSA-65` hybrid signature over the canonical metadata + ciphertext SHA-512 digest).
   - Synchronization merges items deterministically via `(updatedAt, originHost, id)` Last-Write-Wins with explicit deletion tombstones ([docs/rules/distributed-and-desktop.md](rules/distributed-and-desktop.md) §1), verifying `Ed25519 + ML-DSA-65` signatures when `originPeerId` has a pinned Mesh identity.

### 3.4 Import & Export (`pqc-v1` Archive & Ecosystem Formats)

1. **Native `.pebble-vault` (`suite: "pqc-v1"`)**:
   - **Mode 1 — Cluster PQC Encapsulated (`mode: "cluster_kem"`)**: Wraps archive key with the active cluster/node `X25519 + ML-KEM-1024` public key (passwordless, immune to weak-passphrase brute-force).
   - **Mode 2 — Passphrase Encrypted (`mode: "argon2id_xchacha20poly1305"`)**: Derives 256-bit key via `Argon2id` (`time=3, memory=64MiB, threads=4`) + `XChaCha20-Poly1305`.
   - **Mode 3 — Cleartext Portable JSON (`mode: "plain"`)**: Explicit opt-in when passphrase is left blank and cluster-lock is unchecked, surfaced with a clear UI notice.
   - All archives carry a SHA-512 integrity digest and optional node `Ed25519 + ML-DSA-65` hybrid signature.
2. **Ecosystem Interoperability**:
   - **Browser / Password Manager CSV**: Standard `name,url,username,password,note,totp` columns (Chrome, Safari, Edge, Bitwarden, 1Password compatible) for both import and CSV export.
   - **`.env` Files**: Preview parser supporting both **"Bundle as single Environment Group"** and **"Split into individual keys"**.
   - **OpenSSH Key Files**: Direct import of `id_ed25519` / `id_rsa` / `id_ecdsa` private keys (extracting public key and `SHA256:...` fingerprint automatically) and `.pub` / private key export.
   - **Dry-Run Preview & Deduplication**: Import endpoints support `dryRun: true`, matching natural fingerprints (`ssh_key` by public key fingerprint, `website_login` by `primaryHost + username`, `system_key` by `subkind + primaryKey/username + targetNodeId`) with `skip` or `overwrite` conflict resolution.

---

## 4. API, Storage & Multi-Client Surface

### 4.1 SQLite Schema (`state/hub.db`)

- `vault_items`: Stores cleartext index columns (`id`, `kind`, `subkind`, `title`, `subtitle`, `url`, `hosts_json`, `username`, `env_keys_json`, `ssh_public_key`, `ssh_fingerprint`, `ssh_algorithm`, `ssh_host`, `ssh_port`, `target_node_id`, `tags_json`, `auto_approve`, `allowed_bots_json`, `has_totp`, `key_id`, `salt_hex`, `nonce_hex`, `ciphertext_b64`, `origin_host`, `origin_peer_id`, `pq_sig_json`, `last_used_at`, `last_used_by`, `usage_count`, `created_at`, `updated_at`, `deleted_at`).
- `vault_audit`: Ring-capped local usage audit trail (`id`, `item_id`, `item_title`, `actor_kind`, `actor_id`, `caller_cwd`, `action`, `created_at`).

### 4.2 HTTP Control-Plane Endpoints

| Route | Allowed Principals | Purpose |
|---|---|---|
| `GET /api/vault/status` | Admin, Device | Vault status, item counts, PQC suite info, SSH agent socket status, external agent access config |
| `POST /api/vault/config` | Admin | Toggle external agent access, persistent `~/.pebble/vault-ssh.sock`, or one-click install local external agent skill/MCP |
| `GET /api/vault/items` | Admin, Device, Scoped, ExternalAgent | Redacted item summaries (filtered by `AllowedBots` for `principalScoped`; zero ciphertext/plaintext returned) |
| `POST /api/vault/items` | Admin, Device | Create vault item (or generate new `ssh-ed25519` keypair when `generateSsh: true`) |
| `PATCH /api/vault/items/{id}` | Admin, Device | Update metadata, policy, or secret payload |
| `DELETE /api/vault/items/{id}` | Admin, Device | Soft-delete item with `deleted_at` tombstone for Mesh propagation |
| `POST /api/vault/items/{id}/reveal` | **Admin, Device ONLY** (`403` for Scoped/ExternalAgent) | Decrypt and return secret fields + live 6-digit TOTP code & remaining seconds |
| `POST /api/vault/checkout` | Admin, Device, Scoped, ExternalAgent | Request ephemeral `0600` files / env / SSH socket for an item or URL (enforces `autoApprove` vs interactive approval card) |
| `POST /api/vault/import` | **Admin, Device ONLY** | Parse `.pebble-vault`, CSV, `.env` (`group` or `split`), or OpenSSH key (`dryRun: true` preview or commit) |
| `POST /api/vault/export` | **Admin, Device ONLY** | Export `.pebble-vault` (`cluster_kem`, `passphrase`, or `plain`) or `csv` |
| `GET /api/sync/vault` & `POST /api/sync/vault` | Admin, Peer Sync | Exchange PQC `VaultKeyGrant` bundles and incremental signed `VaultItem` rows (also bridged over Mesh sync) |

### 4.3 Multi-Client Native UI Parity

Per [DESIGN.md](../DESIGN.md) and [docs/rules/native-clients.md](rules/native-clients.md):
- **Settings -> Vault (`settings/vault`)** across **Web (`web/`)**, **Apple (`apps/apple` — macOS, iOS, iPadOS single-source SwiftUI via `HubFormStyle` & `HubSheetScaffold`)**, and **Android (`apps/android` — Jetpack Compose Material 3)**:
  - Search bar + 4-way segmented filter (`All · System · SSH · Logins`).
  - Quiet neutral grouped cards (`--card`) with borderless semantic metadata (`·`-separated host, username, bound device, fingerprint, or env key count) and quick actions (copy public key, reveal/copy secret, live TOTP code + countdown, edit, delete).
  - Add / Edit modal supporting all 4 credential shapes, one-tap Ed25519 SSH key generation, device binding selector, and `Auto-allow agents` toggle.
  - Import (with dry-run conflict preview & `.env` bundle/split selector) and Export modal (with PQC cluster lock or passphrase).
  - External Agent access card with one-tap local Skill / MCP setup.
- **`SecretRequestCard` Upgrade** across all three clients:
  - Displays matched Vault items as primary one-tap options when disambiguating or confirming;
  - Includes a default-checked **"Save to Vault"** toggle when entering new credentials manually.

> Related: [Pebble Bot Official Site](https://jarvisluk.github.io/Pebble-Bot/) · [中文官网](https://jarvisluk.github.io/Pebble-Bot/zh/) · [README](../README.md)
