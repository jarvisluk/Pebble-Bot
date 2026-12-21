# Pebble Computer-Use Architecture: macOS Virtual Display, `agent-desktop` & `pebble browser`

## 1. How macOS Virtual Display + Window Borrowing Works

On macOS, Pebble creates an isolated virtual monitor and borrows target application windows onto it without disturbing the user's physical display:

1. **Virtual Display Creation (`CGVirtualDisplay`)** (`internal/desktop/virtual_darwin.{h,m,go}`):
   - Resolves CoreGraphics private classes dynamically at runtime via `NSClassFromString` (`CGVirtualDisplay`, `CGVirtualDisplayDescriptor`, `CGVirtualDisplaySettings`, `CGVirtualDisplayMode`) so no private symbols are hard-linked.
   - Creates a virtual display with sRGB/D65 color primaries and a 60 Hz mode (default `1440x900`, 1x logical=pixel for predictable coordinates and low VideoToolbox overhead).
   - Waits for WindowServer to assign `CGDisplayBounds(displayID)` and exports `PEBBLE_VIRTUAL_DISPLAY_ID` and `PEBBLE_VIRTUAL_DISPLAY_BOUNDS` via `Engine.Env()`.
   - Default `local` mode remains on the native physical display (`HasNativeDisplay: true`, `Mode: "auto"`); dedicated virtual slots (`virtual:<slot>`) create on-demand virtual displays.

2. **Window Borrowing & Returning (`AXUIElement` + `_AXUIElementGetWindow`)**:
   - Locates the target app (`NSWorkspace.runningApplications` or `CGWindowListCopyWindowInfo` by `CGWindowID`) and its `AXUIElement` window.
   - Snapshots original `(origX, origY, origWidth, origHeight)` before moving.
   - Moves the window onto `CGDisplayBounds(virtualDisplayID)` using the macOS cross-display safe sequence (`setPosition -> setSize -> setPosition`) so macOS does not clamp the window back to the source screen.
   - Restores the exact original geometry on `ReturnWindow` / `ReturnAllWindows`, on `desktop_task` completion, and automatically on `Stop()` / `Close()` before destroying the `CGVirtualDisplay`.

3. **Virtual-Display-Scoped Capture & Input**:
   - `display_darwin.go` resolves `PEBBLE_VIRTUAL_DISPLAY_ID` in `mainDisplayMetricsWithEnv`.
   - `sck_darwin.m` matches `SCDisplay.displayID == wantedID` so Stage Remote Desktop v2 streams only the virtual display.
   - `fallback.go` passes `-R x,y,w,h` to `/usr/sbin/screencapture` when capturing a virtual display.
   - `Engine.SendInput` maps normalized `(nx, ny)` through `DisplayMetrics` (`LogicalX + nx*LogicalWidth`), targeting the virtual display directly.

## 2. Unified 3-Layer Computer-Use Architecture

Pebble combines `pebble browser`, `agent-desktop`, and Virtual Display Slots into a strict non-intrusive hierarchy:

| Layer | Tool / Mechanism | When to Use | Physical Screen Impact |
|---|---|---|---|
| **Layer 1: Web / DOM / Electron CDP** | `pebble browser` (`mode="browser"`, `--session`, `--auto-connect --pin-tab`, or Electron `--cdp`) | All web navigation, form filling, scraping, and Electron web contents | Zero (headless or pinned tab, no screen lock) |
| **Layer 2: Native GUI Headless AX** | `agent-desktop` (`snapshot --app <App> -i`, `click`/`type`/`set-value @ref`) | Native macOS/Linux/Windows apps with an accessible UI tree | Zero (AX API operates without stealing focus or moving pointer) |
| **Layer 3: Virtual Display + Window Borrow** | `virtual:<slot>` (`CGVirtualDisplay` on macOS, `Xvfb` on Linux) + `pebble desktop window borrow/return` + `agent-desktop --headed` / `pebble browser --headed` | Visual layout verification, canvas/WebView/non-AX UI, `--headed` pointer clicks, or Stage Remote Desktop takeover | Zero on physical monitor (windows are borrowed onto the virtual display and auto-returned) |
| **Layer 4: Physical Desktop Fallback** | `local` + `Coordinator` lease (`WaitPhysicalUserIdle`, `WaitHumanYield`, `request_takeover`) | When the user explicitly requests physical-screen interaction, or for visual/hardware/interactive screen blockers a bot cannot automate (QR, CAPTCHA, Passkey/biometrics, SSO/push verification, OS prompts, payment/final confirmation; standard username/password logins and 2FA/OTP use `request_secret` first — never proactively refuse or stop passively) | Respects physical user HID priority |

## 3. Control Surfaces

- **HTTP API**:
  - `POST /api/desktop/window/borrow` (`{target, app, windowId}`)
  - `POST /api/desktop/window/return` (`{target, id, all}`)
  - `GET /api/desktop/window/borrowed?target=virtual:<slot>`
- **CLI**:
  - `pebble desktop window borrow --target virtual:<slot> --app <App>`
  - `pebble desktop window return --target virtual:<slot> --all`
  - `pebble desktop window list --target virtual:<slot>`
- **Automatic Task Lifecycle**:
  - `desktop_task` targeting `virtual:<slot>` with `app` specified automatically borrows the app window before launching the worker and returns all borrowed windows on task completion or cancellation.

> Related: [Pebble Bot Official Site](https://jarvisluk.github.io/Pebble-Bot/) · [中文官网](https://jarvisluk.github.io/Pebble-Bot/zh/) · [README](../README.md)
