# Pebble Primary Vault Sync, AutoFill & Agent Invocation Guide

This guide covers running **Pebble Vault** as a primary password and passkey vault across Apple devices (iOS / macOS), desktop browsers (Chrome & Microsoft Edge), and zero-plaintext AI agents (internal Pebble Bots and external host agents).

---

## 1. Architecture Overview

Pebble Vault acts as the local-first primary source of truth. Credentials imported from Apple Passwords (FIDO CXF), Chrome CSV, or Microsoft Edge CSV are deduplicated with `onConflict: "merge"` and default to `autoApprove: false` so imported accounts never grant silent bot access without review.

```mermaid
flowchart LR
    subgraph Sources["Multi-Source Imports (Dedup Merge)"]
        AppleCXP["Apple Passwords (FIDO CXF)"]
        ChromeCSV["Chrome CSV / Extension"]
        EdgeCSV["Edge CSV / Extension"]
    end

    subgraph Hub["Pebble Hub (Local Primary Vault)"]
        ImportAPI["POST /api/vault/import (merge, autoApprove=false)"]
        Store["Encrypted Vault Store (XChaCha20-Poly1305 + Mesh PQC Sync)"]
        ItemsAPI["GET / POST /api/vault/items"]
        OTPAPI["POST /api/vault/otp (TOTP / HOTP / Steam)"]
        PasskeyAPI["POST /api/vault/passkey/assert (WebAuthn)"]
        ExportAPI["POST /api/vault/export (CXF / CSV)"]
    end

    subgraph Clients["Human AutoFill Clients"]
        AppleAF["iOS / macOS AutoFill Provider"]
        BrowserExt["Chrome & Edge MV3 Extension (Native Messaging / HTTP)"]
    end

    subgraph Agents["Zero-Plaintext Agent Consumers"]
        CLI["pebble vault CLI"]
        MCP["pebble mcp --vault"]
    end

    AppleCXP --> ImportAPI
    ChromeCSV --> ImportAPI
    EdgeCSV --> ImportAPI
    ImportAPI --> Store
    Store --> ItemsAPI
    Store --> OTPAPI
    Store --> PasskeyAPI
    Store --> ExportAPI

    ItemsAPI --> AppleAF
    PasskeyAPI --> AppleAF
    ExportAPI --> AppleCXP

    ItemsAPI --> BrowserExt
    OTPAPI --> BrowserExt
    PasskeyAPI --> BrowserExt

    OTPAPI --> CLI
    PasskeyAPI --> CLI
    OTPAPI --> MCP
    PasskeyAPI --> MCP
```

---

## 2. Apple Passwords CXP & AutoFill Provider Xcode Capability Checklist

The Swift 6 bridge implementations live in:
- `apps/apple/Pebble/Vault/CredentialExchangeBridge.swift` (`#if canImport(AuthenticationServices)`, `@available(iOS 26.0, macOS 26.0, *)`)
- `apps/apple/Pebble/Vault/AutoFillProviderCore.swift` (`#if canImport(AuthenticationServices)`, `@available(iOS 17.0, macOS 14.0, *)`)

Before enabling OS-level AutoFill and Apple Passwords Credential Exchange (CXP) in `Pebble.xcodeproj`, complete this checklist:

1. **Add AutoFill Credential Provider Extension Target**:
   - In Xcode, add a new **AutoFill Credential Provider Extension** target (`PebbleAutoFillExtension`) for iOS and macOS.
   - Include `AutoFillProviderCore.swift` in the extension target and subclass `PebbleCredentialProviderViewController` as the principal class.
2. **Shared App Group & Keychain Access Group**:
   - Enable **App Groups** (e.g., `group.com.pebble.vault`) on both the main `Pebble` app target and `PebbleAutoFillExtension` so the extension can read the local Hub URL and device bearer token.
   - Enable **Keychain Sharing** with a shared access group for the Hub bearer token.
3. **AutoFill Capabilities (`Info.plist` on `PebbleAutoFillExtension`)**:
   - Under `NSExtension -> NSExtensionAttributes -> ASCredentialProviderExtensionCapabilities`:
     - `ProvidesPasswords = YES`
     - `ProvidesPasskeys = YES`
     - `ProvidesOneTimeCodes = YES`
     - `ShowsConfigurationUI = YES`
4. **FIDO Credential Exchange (CXP) Capability (iOS 26 / macOS 26+)**:
   - Enable the **Credential Exchange** capability (`com.apple.developer.authentication-services.credential-exchange`) on the main `Pebble` app target.
   - Register the CXP import/export handler with `ASCredentialImportManager` and `ASCredentialExportManager`, wiring raw CXF payloads through `CredentialExchangeBridge.pushImportedCXFData(_:source:dryRun:)` and `CredentialExchangeBridge.pullExportedCXFData()`.
5. **User Activation on Device**:
   - **iOS / iPadOS**: *Settings -> General -> AutoFill & Passwords -> AutoFill From* -> enable **Pebble**.
   - **macOS**: *System Settings -> General -> AutoFill & Passwords -> AutoFill From* -> enable **Pebble**.

---

## 3. Chrome & Microsoft Edge Extension Setup (macOS)

The shared Manifest V3 extension lives in `extensions/pebble-vault-browser/` and supports both Google Chrome and Microsoft Edge.

### 3.1 Load the Extension

- **Google Chrome**:
  1. Open `chrome://extensions` and enable **Developer mode**.
  2. Click **Load unpacked** and select `extensions/pebble-vault-browser/`.
  3. Copy the 32-character **Extension ID**.
- **Microsoft Edge**:
  1. Open `edge://extensions` and enable **Developer mode**.
  2. Click **Load unpacked** and select `extensions/pebble-vault-browser/`.
  3. Copy the 32-character **Extension ID**.

### 3.2 Install the Native Messaging Host (`com.pebble.vault`)

Run the macOS installer script to register `com.pebble.vault.json` in both Chrome and Edge `NativeMessagingHosts` directories:

```bash
chmod +x extensions/pebble-vault-browser/native-host/install-macos.sh
./extensions/pebble-vault-browser/native-host/install-macos.sh \
  --chrome-id <CHROME_EXTENSION_ID> \
  --edge-id <EDGE_EXTENSION_ID>
```

The script installs manifests to:
- `~/Library/Application Support/Google/Chrome/NativeMessagingHosts/com.pebble.vault.json`
- `~/Library/Application Support/Microsoft Edge/NativeMessagingHosts/com.pebble.vault.json`

### 3.3 Local Hub HTTP Fallback

When Native Messaging is not installed or unavailable, the extension automatically falls back to local Hub HTTP (`http://127.0.0.1:3789`). Open the extension popup -> **Settings (`⚙`)**, select **Auto** or **Local Hub HTTP only**, and enter your Hub device/user bearer token.

---

## 4. Bot & External Agent Usage Examples

Agents never receive raw master secrets or TOTP seeds in LLM context. Instead, they invoke scoped endpoints that return short-lived codes or signed WebAuthn assertions.

### 4.1 Multi-Source Deduplicated Import (`merge` + `autoApprove: false`)

Preview or commit imports from Apple Passwords CXF or Chrome/Edge CSV:

```bash
# Dry-run Apple Passwords CXF import
curl -sS -X POST http://127.0.0.1:3789/api/vault/import \
  -H "Authorization: Bearer $PEBBLE_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "format": "cxf",
    "source": "icloud",
    "onConflict": "merge",
    "autoApprove": false,
    "dryRun": true,
    "content": "<cxf-json-string>"
  }'

# Commit Chrome or Edge CSV export with merge deduplication
pebble vault import --format csv --source edge --on-conflict merge --auto-approve=false ./edge-passwords.csv
```

### 4.2 CLI Examples (`pebble vault`)

```bash
# Fetch a live TOTP / HOTP / Steam Guard code by domain or item ID
pebble vault otp --domain github.com --username alice
pebble vault otp --item-id v_01JXYZ...

# Produce a WebAuthn passkey assertion for an automated browser login
pebble vault passkey assert \
  --rp-id github.com \
  --origin https://github.com \
  --challenge "dGhpcy1pcy1hLWNoYWxsZW5nZQ"
```

### 4.3 MCP Examples (`pebble mcp --vault`)

External coding agents (Claude Code, Codex, Cursor) and internal Pebble Bots invoke vault tools directly over stdio MCP:

- **`get_vault_otp`**:
  ```json
  {
    "name": "get_vault_otp",
    "arguments": {
      "domain": "github.com",
      "username": "alice"
    }
  }
  ```
  Returns `{ "code": "482910", "nextCode": "913044", "remainingSec": 18, "period": 30, "otpType": "totp" }`.

- **`use_vault_passkey`**:
  ```json
  {
    "name": "use_vault_passkey",
    "arguments": {
      "rpId": "github.com",
      "origin": "https://github.com",
      "challenge": "dGhpcy1pcy1hLWNoYWxsZW5nZQ"
    }
  }
  ```
  Returns the signed WebAuthn assertion JSON (`credentialId`, `rpId`, `clientDataJSON`, `authenticatorData`, `signature`) without exposing the underlying passkey private key.

---

## 5. SSH Config Sync (CLI-Only Security Boundary)

Managing managed `Host` blocks in `~/.ssh/config` is intentionally exposed only through the local CLI (`pebble vault ssh-config sync` / standalone `pebble-vault ssh-config sync`) rather than over the Hub HTTP API, so remote API clients cannot mutate local OpenSSH configuration files.

```bash
pebble vault ssh-config sync              # write managed Host blocks into ~/.ssh/config
pebble vault ssh-config sync --dry-run    # preview managed block diff without modifying ~/.ssh/config
```
