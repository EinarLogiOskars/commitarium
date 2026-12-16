# The Phone App: Implementation Plan

**Status:** written 2026-12-16 after 0.21.0. The user asked for the full
experience on the phone as a native app (Tauri mobile, iOS and Android from
the same React code), skipping a browser-served stop on the way. Decisions
marked **[D#]** were made without the user and wait for their check; see
"Decisions to check" at the end.

## Why

The thin client work (THIN_CLIENT_PLAN T1–T3, 0.18.0) moved every piece of
work onto the server, so nothing waits for a window. A phone can now be one
more client that attaches to a server: talk to Mayka, answer cards and
approvals, follow work, deploy, and open the apps it built.

## What the phone is

A Tauri 2 mobile build of the existing desktop app, in **server mode only**.
It pairs with a server exactly as the Mac does in remote mode and keeps its
device key in the phone's keychain. There is no "this computer" mode on a
phone: no Docker, no local folders, no local git.

What the desktop already gives us (audit of 2026-12-16):

- Remote mode is a supported cut of the UI: about 20 screens branch on
  `connectedServer()` and swap local-only parts for server ones (import from
  URL instead of a folder, Git remote instead of local sync, server backups
  instead of local ones).
- Transport is mutual TLS with pinned Ed25519 certificates on the host
  gateway (port 7443), set up by SPAKE2 pairing with a one-time code. Tailscale
  only supplies the address. None of this is desktop-specific.
- React reaches the server through the in-process loopback bridge
  (`host/src/bridge.rs`), which holds the mTLS client. Coordinator streams are
  SSE read by the webview; host events are relayed by Rust as Tauri events.

What stops a mobile build today:

1. The host sidecar: `externalBin` and `pnpm build:host` in `tauri.conf.json`.
2. Desktop start-up in `lib.rs` runs on every platform: Docker runtime, host
   launch, local host restarts, app pages.
3. `keyring` has no Android backend (falls back to a mock store, so the key
   would change every launch).
4. `tauri-plugin-updater` has no mobile support.
5. Extra windows (`open_app_window`, print windows): a phone has one window.
6. Desktop window sizes (min 960×640) and a capability file without a
   platform scope.

## Steps

Each step is its own PR, reviewed and merged on green.

### M1: A mobile build that starts

- `#[cfg(desktop)]` around local-mode start-up (Docker, host launch, local
  host relay restarts, app pages, updater, exit flow, snapshot, backups to
  local paths, local git handoff, import from folder, provider CLIs). The
  mobile build registers only the commands it can serve; `connection_mode`
  always answers "server" or "not paired".
- `tauri.ios.conf.json` / `tauri.android.conf.json` overrides: no
  `externalBin`, no `build:host`, phone-sized window, mobile capability file.
- `tauri ios init`; the generated `gen/apple` project is committed.
- Done when the app starts in the iOS Simulator and shows the pairing screen.
- CI: a `cargo check --target aarch64-apple-ios-sim` job (and the Android
  target from M7) so desktop changes don't break the phone build.

### M2: Pairing a phone

- The phone keeps its device key in the iOS keychain (`keyring`'s Apple
  store works on iOS) and names itself from the device model instead of
  `hostname`.
- Pair by pasting the `commitarium://…` line, or by scanning it: the Mac's
  "Add device" dialog also shows the line as a QR code, and the phone scans
  it with `tauri-plugin-barcode-scanner`. **[D2]**
- The server lists the phone among its devices and can revoke it like any
  other.
- Done when the Simulator pairs with the homelab and the bridge reaches the
  coordinator.

### M3: Staying attached

- The bridge and the host event relay run on mobile.
- iOS suspends sockets in the background: on resume the app re-opens the
  bridge if needed, the SSE streams resume from `Last-Event-ID`, and the
  relay catches up (it already does after a reconnect).
- A plain "Can't reach <server>" state with Retry, in the same words as the
  desktop's remote mode, when the phone is off the tailnet.

### M4: Phone layout

- One layout switch for narrow screens (under 700 px wide), in CSS and a
  `usePhone()` hook, rather than a second set of screens. **[D3]**
- Bottom tabs: **Mayka** (the chat, full screen), **Projects**, **Apps**,
  **Inbox**. Settings sits behind the avatar at the top.
- Every screen the desktop shows in server mode works on the phone, Developer
  mode included **[D1]**: project workspace with its cards and pages, work
  order, review and merge, plan and vision, the Work graph (pinch zoom and
  drag in place of scroll hints), deploys, publishing, server settings,
  devices, backups.
- Left out on the phone, because they need a computer: import from a folder,
  local sync and folder handoff, local backups, stack start and stop, app
  updates (the store or a reinstall updates the phone app).
- Safe areas and the on-screen keyboard: the composer stays above the
  keyboard; drafts already survive switching chats (#301).
- Attachments from the photo library and camera through the file input.

### M5: Opening apps

- A preview opens full screen inside the app, in the same framing page the
  desktop's app windows use, with a back bar ("← Apps") like the Apps page
  strip from 0.20.1. Its traffic goes through the bridge tunnel as on the
  desktop. **[D4]**
- A deployed app opens in the phone's browser at its published address
  (Tailscale name or domain), as the desktop does.

### M6: Notifications while open

- Attention items (cards waiting, work needing the user, failures) notify
  through `tauri-plugin-notification` while the app is open or recently
  backgrounded, by the same rules the desktop uses.
- Push notifications with the app closed need APNs/FCM and a relay on the
  server: left for later. **[D5]**

### M7: Android

- A keystore-backed store for the device key: a small Tauri mobile plugin
  in Kotlin using the Android Keystore to encrypt the key file in app data,
  behind the same `device_identity` interface.
- `tauri android init`, the Android Simulator/emulator check, and the CI
  target.
- Done when an emulator pairs with the homelab. **[D6]**

### M8: Getting it onto phones

- iOS: without a paid Apple developer account, install from Xcode onto the
  user's own iPhone; the install lasts 7 days. With an account: TestFlight,
  no expiry. **[D7]**
- Android: a signed APK attached to each GitHub release by the release
  workflow.
- WHATS_NEW and the website get a "Commitarium on your phone" section once
  M1–M5 are in a release.

## Order

M1 → M2 → M3 → M4 → M5 ship as the first phone release (iOS). M6 and M7
follow. M8's Android half rides with M7; the iOS half waits on [D7].

## Decisions to check

- **[D1] Full app, Developer mode included.** The user asked for the full
  experience, so the phone gets every server-mode screen, not a cut-down
  companion. Only what needs a computer is left out.
- **[D2] Pairing by QR as well as by pasting.** Typing a long line on a phone
  is error-prone; the Mac shows a QR next to the line.
- **[D3] One responsive app, not separate phone screens.** Keeps one code
  path; screens that cannot work narrow get a phone-specific layout inside
  the same component.
- **[D4] Previews open full screen inside the app; deployed apps in the
  browser.** Tauri mobile has one window, so "native windows" from the
  THIN_CLIENT_PLAN T4 note become a full-screen view with a back bar.
- **[D5] No push notifications yet.** They need an Apple account (APNs) and a
  relay; notifications work while the app is open or recently backgrounded.
- **[D6] iOS first, Android second.** iOS works with the existing keychain
  code; Android needs a keystore plugin first.
- **[D7] Apple developer account.** Open: without it the iPhone install
  expires every 7 days. Building and testing in the Simulator needs no
  account.
