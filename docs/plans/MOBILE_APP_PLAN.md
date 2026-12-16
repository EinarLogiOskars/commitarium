# The Phone App: Implementation Plan

**Status:** written 2026-12-16 after 0.21.0, revised after review the same
day. The user asked for the full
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

- `#[cfg(desktop)]` around local-mode start-up (Docker, local host launch,
  local host restarts, updater, exit flow, snapshot, backups to local paths,
  local git handoff, import from folder, provider CLIs). The app pages server
  (`app_pages.rs`) stays: M5 needs it. `generate_handler!` takes a `#[cfg]`
  per command; the `build.rs` command list and its sync test follow.
- The split is wider than one block: `app_data_dir` and `notify_attention`
  move out of `desktop_services`; `host.rs` splits into a remote part
  (bridge, relay, `coordinator_connection`) and a local part; `launch` does
  nothing on a phone with no server paired; `forget` never falls back to
  "this computer" on a phone. `tauri-plugin-updater` is gated by
  `target_os` in Cargo.toml as well as in `lib.rs`.
- Frontend: `connection_mode` says whether this is a phone. A phone with no
  server goes straight to a pairing-only screen (no "this computer"), and
  never mounts the updater, stack, Docker or exit UI.
- `tauri.ios.conf.json` / `tauri.android.conf.json` overrides:
  `"externalBin": []`, `beforeDevCommand: "pnpm dev"`,
  `beforeBuildCommand: "pnpm build"`, and a capability with
  `"platforms": ["iOS", "android"]`. Vite listens on `TAURI_DEV_HOST` for a
  physical device.
- `tauri ios init`; the generated `gen/apple` project is committed, with
  Info.plist keys: `NSLocalNetworkUsageDescription` (pairing to a LAN
  address triggers iOS's Local Network prompt; a denial shows as "Can't
  reach"), `NSCameraUsageDescription` and `NSPhotoLibraryUsageDescription`
  (attachments; without them picking the camera crashes), and ATS
  `NSAllowsLocalNetworking` for M5.
- Done when the app starts in the iOS Simulator and shows the pairing screen.
- CI: a `cargo check --target aarch64-apple-ios-sim` job on a macOS runner,
  with a built `dist` for `generate_context!` (and the Android
  target from M7) so desktop changes don't break the phone build.

### M2: Pairing a phone

- The phone keeps its device key in the iOS keychain (`keyring`'s Apple
  store works on iOS). It cannot run `hostname`, and iOS only reports
  "iPhone" as the device name, so the pairing screen has a name field,
  "iPhone" by default. The keychain error text names the platform.
- Pair by pasting the `commitarium://…` line, or by scanning it: the Mac's
  "Add device" dialog also shows the line as a QR code, the app registers
  the `commitarium://` scheme with `tauri-plugin-deep-link`, and the
  iPhone's own Camera app opens Commitarium with the line filled in. No
  scanner plugin or camera prompt. **[D2]**
- The server lists the phone among its devices and can revoke it like any
  other.
- Done when the Simulator pairs with the homelab and the bridge reaches the
  coordinator, and then on the user's own iPhone with a free Xcode personal
  team (7-day install, no paid account), which is the first real test of
  iOS Tailscale, the Local Network prompt and suspension.

### M3: Staying attached

- The bridge and the host event relay run on mobile.
- iOS can take back listening sockets while the app is suspended, and the
  bridge, its tunnels, the Forgejo listener and the app pages server all
  stop quietly when their accept fails, while `Host.servers` still holds
  the bridge. On `RunEvent::Resumed` each listener is probed and, when
  dead, rebound on the same port with the same tokens (`Bridge::rearm()`),
  so nothing in the webview changes. The SSE streams then resume from
  `Last-Event-ID` and the relay catches up, as they already do after a
  reconnect.
- A plain "Can't reach <server>" state with Retry, in the same words as the
  desktop's remote mode, when the phone is off the tailnet.

### M4: Phone layout

M4a ships with M1–M3 and M5 as the first phone release; M4b follows.

- One layout switch for phones (narrow, or `pointer: coarse`, so landscape
  counts), in CSS and a `usePhone()` hook, rather than a second set of
  screens. The app is portrait-only at first. **[D3]**
- **M4a:** the chat, cards and approvals, Inbox, Apps, projects with their
  work orders and status, server status.
- **M4b:** the Work graph, review and merge, plan and vision, publishing,
  devices, backups and the rest of Settings.
- Bottom tabs: **Mayka** (the chat, full screen), **Projects**, **Apps**,
  **Inbox**. Settings sits behind the avatar at the top.
- By the end of M4b every screen the desktop shows in server mode works on
  the phone, Developer mode included **[D1]**; the Work graph gets pinch
  zoom and drag in place of scroll hints.
- Forgejo and history links: the desktop opens the bridge's Forgejo port in
  the browser, which on iOS suspends the app and its listener. On the phone
  they open in-app the way previews do (M5).
- Left out on the phone, because they need a computer: import from a folder,
  local sync and folder handoff, local backups, stack start and stop, app
  updates (the store or a reinstall updates the phone app).
- Safe areas and the on-screen keyboard: the composer stays above the
  keyboard; drafts already survive switching chats (#301).
- Attachments from the photo library and camera through the file input.

### M5: Opening apps

- A phone has one window, and the framing page (`app_pages.rs`) refuses to
  be framed, for good reason: inside `tauri://localhost` a preview's
  sign-in cookies would be third-party and WebKit drops them (ADR-029). So
  on a phone the main webview itself navigates to the framing page's
  `http://127.0.0.1:<port>` address, with the project and preview in the
  query string instead of `__COMMITARIUM_APP__`, and its "← Apps" bar
  navigates back to the app through a Rust command. Coming back reloads the
  app; drafts survive (#301). The app page capability gains a phone variant
  for the main window, limited to that address. Preview traffic goes
  through the bridge tunnel as on the desktop. **[D4]**
- A deployed app opens in the phone's browser at its published address
  (Tailscale name or domain), as the desktop does.

### M6: Notifications while open

- Attention items (cards waiting, work needing the user, failures) notify
  through `tauri-plugin-notification` while the app is open, by the same
  rules the desktop uses; permission is asked on first use. iOS suspends a
  backgrounded app within seconds, so closed-app notifications are push
  (below).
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

M1 → M2 → M3 → M4a → M5 ship as the first phone release (iOS); M4b next. M6 and M7
follow. M8's Android half rides with M7; the iOS half waits on [D7].

## Decisions to check

- **[D1] Full app, Developer mode included,** in two stages: the first
  release has the daily screens (M4a), the rest follows (M4b). Only what
  needs a computer is left out.
- **[D2] Pairing by QR as well as by pasting.** The Mac shows a QR next to
  the line; the iPhone's Camera opens the app through the `commitarium://`
  link.
- **[D3] One responsive app, not separate phone screens.** Keeps one code
  path; screens that cannot work narrow get a phone-specific layout inside
  the same component.
- **[D4] Previews open full screen inside the app; deployed apps in the
  browser.** Tauri mobile has one window, so "native windows" from the
  THIN_CLIENT_PLAN T4 note become the main view navigating to the preview's
  page and back.
- **[D5] No push notifications yet.** They need an Apple account (APNs) and a
  relay; notifications work while the app is open.
- **[D6] iOS first, Android second.** iOS works with the existing keychain
  code; Android needs a keystore plugin first.
- **[D7] Apple developer account.** Open: without it the iPhone install
  expires every 7 days. The Simulator and a free personal team on the
  user's own iPhone need no paid account.
- **[D8] Portrait only at first.** Simpler layouts; landscape later if
  wanted.
