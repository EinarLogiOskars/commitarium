# Releasing Commitarium

Commitarium releases have two coordinated outputs:

1. versioned multi-architecture service images in GitHub Container Registry;
2. native installers and signed update artifacts attached to a draft GitHub
   release.

The desktop embeds the release Compose configuration and uses its own package
version as the service-image tag. Those versions must remain synchronized.
The release override also fixes `COMMITARIUM_RUNNER_MODE` to `real_agents`;
simulation remains a development default and must never leak into an installed
release.

## One-time repository setup

- Enable GitHub Actions for the repository.
- After the first image publication, make all five GHCR packages public. The
  installed application performs anonymous pulls and cannot use private package
  credentials:
  - `commitarium-coordinator`
  - `commitarium-worker`
  - `commitarium-codex-worker`
  - `commitarium-claude-worker`
  - `commitarium-voice` (Mayka's voice on a call; optional in the stack)
  - `commitarium-voice-card` (the same for a server with an NVIDIA graphics card; `linux/amd64` only)
- Keep the workflows' `contents: write` and `packages: write` permissions
  available to `GITHUB_TOKEN`.
- Configure the repository Actions secrets `TAURI_SIGNING_PRIVATE_KEY` and
  `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`. The private updater key must never be
  committed. The corresponding public key is embedded in `tauri.conf.json`.

There are two separate kinds of signing here. Every automatic-update payload is
signed with Commitarium's updater key, and the installed app refuses payloads
whose signature does not match its embedded public key. This protects the
update channel without an Apple or Microsoft developer account.

The operating-system installers themselves use ad-hoc signing on macOS and no
commercial signing certificate on Windows, by design. Commitarium is a
personal, source-available project; production code-signing certificates are
out of scope (see the Phase 5 entry in [the plan](plans/PROJECT_PLAN.md)). The
README documents the one-time Gatekeeper/SmartScreen approval. If the project
is ever distributed broadly, add Apple Developer ID signing and notarization
and Windows code signing without removing updater signatures.

Keep a recoverable offline backup of the updater private key and its password.
Losing it means existing installations cannot accept another automatic update.
To rotate a key without requiring a manual reinstall, first ship an update
signed by the old key that embeds the new public key; only subsequent releases
may be signed by the new key.

### Phone apps

The release workflow builds the phone apps only once their secrets exist;
until then each job leaves a notice and the release goes on without it.

**Android.** A signed APK is attached to the release. Make an upload key once,
on your own computer, and keep the file and password in an offline backup:
losing it means installed copies cannot update to a later APK.

```bash
keytool -genkeypair -keystore commitarium-upload.jks -alias upload -keyalg RSA -keysize 4096 -validity 10000
```

Then set the Actions secrets `ANDROID_KEYSTORE_BASE64` (the output of
`base64 -i commitarium-upload.jks`), `ANDROID_KEYSTORE_PASSWORD` (used for the
key too) and `ANDROID_KEY_ALIAS` (`upload`).

**iPhone.** Each release is built on the self-hosted Mac runner and uploaded
to TestFlight. It needs a paid Apple Developer Program membership, then once:

- in App Store Connect, an app with the bundle ID `com.einarlogi.commitarium`;
- under Users and Access → Integrations, an App Store Connect API key with the
  Admin role, which lets Xcode use Apple's cloud-managed distribution
  certificate;
- the Actions secrets `APPLE_DEVELOPMENT_TEAM` (the team ID),
  `APPLE_API_ISSUER` (the issuer ID), `APPLE_API_KEY` (the key ID) and
  `APPLE_API_PRIVATE_KEY` (the whole contents of the `.p8` file).

Xcode signs automatically with that key, in a keychain made for the build;
the key file and the keychain are removed afterwards. The Mac must be on and
its runner running when you tag, or the iPhone job waits for it. A build
number is the version, so re-running the job after its upload succeeded is
refused as a duplicate: fix a failed upload with a new version. Testers install through the TestFlight app; App Store
review is a separate step not covered here.

## Prepare a version

Choose a semantic version such as `0.2.0` and update it in all eight locations:

- `desktop/package.json`
- `desktop/src-tauri/tauri.conf.json`
- `desktop/src-tauri/Cargo.toml`
- the `commitarium` package entry in `desktop/src-tauri/Cargo.lock`
- the default `COMMITARIUM_IMAGE_TAG` in `compose.release.yml`
- `desktop/src-tauri/host/Cargo.toml`, and its entry in `Cargo.lock`, because
  the app refuses a bundled host of another version
- the Commitarium client version in `internal/codexadapter/adapter.go`

Let Cargo update its lockfile entry after changing `Cargo.toml`, then verify the
release metadata:

```sh
./scripts/verify-release-version.sh 0.2.0
docker compose -f compose.yml -f compose.release.yml config >/dev/null
```

Run the local checks before tagging:

```sh
go test ./...
cd desktop
pnpm install --frozen-lockfile
pnpm build
cargo test --locked --manifest-path src-tauri/Cargo.toml
```

Commit the version bump, merge it to `main`, and create an annotated tag whose
name exactly matches that version:

```sh
git tag -a v0.2.0 -m "Commitarium v0.2.0"
git push origin main
git push origin v0.2.0
```

Do not reuse or move a published release tag. Fix a failed release with a new
version after correcting the cause.

## What the tag starts

`publish-images.yml` validates the tag and builds these Linux images for both
`amd64` and `arm64`:

- coordinator;
- simulated worker;
- Codex lead/reviewer worker;
- Claude lead/reviewer worker.

Each image receives the release-version tag and a commit-SHA tag. The workflow
also publishes provenance and an SBOM. The release Compose override removes all
local `build` sections and selects the real-agent coordinator, so an installed
app can only pull these published images and routes work to its connected Codex
or Claude lead/reviewer profiles.

`publish-desktop.yml` builds and uploads:

- a universal macOS DMG containing native Apple Silicon and Intel code, built
  on the self-hosted Mac runner, so it must be on when you tag;
- a Windows x86-64 NSIS installer;
- a Linux x86-64 AppImage.

For servers it attaches the host program, `commitarium-host-linux-x86_64` and
`commitarium-host-linux-aarch64`, each with a `.sha256` and an updater `.sig`,
and `install-host.sh`, which the install line downloads from the latest
release. A server updates its host from these files when its user chooses to.

Once their secrets are set (see Phone apps), it attaches a signed Android APK,
`Commitarium_<version>_android_arm64.apk`, and uploads the iPhone build to
TestFlight.

It also uploads each platform's signed updater payload and a `latest.json`
manifest. A final workflow job downloads that manifest from the draft and
checks its version, signatures, secure download URLs, and coverage for Apple
Silicon macOS, Intel macOS, Windows x86-64, and Linux x86-64.

Installed apps enforce `requireSignedVersion`: an update's signature must name
the version it was signed for, in its trusted comment, or the app refuses to
install it. Tauri CLI 2.12 and later write that when `tauri build` signs, so
the lockfile must keep the CLI at 2.12 or newer; the manifest check fails a
release whose signatures lack the version. Releases up to 0.8.1 were signed
without it, which is why updating to them failed in the app.

The artifacts remain on a draft regular release. This keeps a partially
completed matrix or an untested artifact from becoming visible automatically,
while publishing the approved draft makes it discoverable through GitHub's
`releases/latest` update endpoint. GitHub excludes drafts and prereleases from
that endpoint, so 0.x builds on the normal update channel must remain regular
releases rather than prereleases.

## Verify and publish

Before publishing the draft release:

1. Confirm that both release workflows completed successfully.
2. Confirm that every GHCR version tag has `linux/amd64` and `linux/arm64`
   manifests (`commitarium-voice-card` has `linux/amd64` only) and remains
   publicly pullable without a registry login.
3. Install the artifact on a clean machine for each supported operating system.
4. With Docker stopped, confirm that the loading screen gives an actionable
   Docker message and retry works.
5. With Docker running and no local Commitarium images, confirm that startup
   pulls the versioned images, reaches Projects, and creates data in the OS
   application-data directory rather than the source checkout.
6. Quit and relaunch to confirm that persisted data is retained and healthy
   startup goes directly to Projects.
7. Confirm the draft contains `latest.json`, signed updater payloads, and their
   `.sig` files.
8. Review generated release notes, then publish the draft release manually.

The first updater-enabled version is a bootstrap release: existing builds that
do not contain the updater still require a manual download. After that version
is installed, later published releases can be installed from inside the app.

## Development versus release Compose

Developers run `compose.yml` by itself and retain its local `build` definitions:

```sh
docker compose up --build -d
```

Installed desktop builds materialize embedded copies of `compose.yml` and
`compose.release.yml` in the application's data directory. They combine both
files, set `COMMITARIUM_IMAGE_TAG` to the desktop version, pull missing images,
and start with builds disabled. This separation prevents a user's installation
from depending on a source checkout while preserving the existing local
development loop.
