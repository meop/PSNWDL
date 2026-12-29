# PSNWDL design

What the code does not say on its own: scope, invariants, flows, the reasons behind decisions, known limits and
direction. The README covers what users see (install, settings, the archive layout); this file covers what a change must
not break.

## Purpose and scope

PSNWDL browses and caches Sony's public update packages for PS3, PS4 and PS Vita titles, and the latest firmware for
PS3, PS4, PS5 and PS Vita. It stores the packages verbatim, verified, in an archive on disk. For PS3 it can also install
cached update PKGs into an RPCS3 `dev_hdd0/game` tree.

It does not patch, bypass DRM, or modify a package. The only decryption is the local NPDRM unwrap that PS3 install needs
(`internal/pkg`). PS5 title updates are not supported; PS5 supplies firmware only.

It is a rework of PySN (download) and PyKG (extract and install) as one app. The first plan, in git history as
`PLAN.md`, also proposed an auto-sync toggle, extraction chained after a download, and a manual DLC box. The shipped app
has none of them: nothing installs automatically (see Invariants), nothing polls, and DLC is not covered.

## Invariants

**Only verified bytes reach the Library.** A job writes to a `.part` file of its own, verifies size and SHA-1, then
publishes it atomically, never over an existing file. A failed, canceled or retried download deletes only its `.part`
file and leaves any completed file alone. A verified download's whole-file SHA-1 goes into its archive root's `SHA1SUMS`
(see the shared layout). The Library scan skips `.part` files, so an in-progress download is never listed. PS3 and Vita
packages hash everything but the trailing 32-byte digest; PS4 and PS5 files, and firmware, hash the whole file when Sony
supplies a hash.

**Nothing installs automatically.** The queue only downloads and verifies. Install is a separate click per title or for
all titles, and it considers only PKGs in PSNWDL's own archive, not an arbitrary folder. Installs are serialized by
`App.installMu`, so one title's versions are never extracted by two installs at once. Within a title they run in
ascending version order, and a failure skips that title's remaining versions. An earlier plan to chain install after
download, and installing from any folder, were dropped; do not add an auto-install flag to `jobs.Request` or a
post-verify install step to `Queue.run`.

**Emulator updates use the playable version.** Sony's updates and the stored packages are compared with the newer of the
registered game's version and its patch in RPCS3. Download queues the missing newer packages; Install scans the
registered games' archives and serializes extraction. Completed archives stay in place. The Emulator pane refreshes
local status from cached Sony metadata.

**Every storage operation uses the effective roots.** Download, scan, delete, watch, reconcile and install all resolve
the per-platform override (`ps3`, `ps4`, `ps5`, `psvita` under `storage.platforms`), else `<library_dir>/<mode>/@title`
and `@firmware`. Nothing hardcodes the fallback layout.

**Configuration is published as immutable snapshots.** Readers take a snapshot under `cfgMu` and use it without holding
the lock through file or network work. A caller's config value is cloned (including the platforms map) before it is
published, because the caller may keep editing its copy.

**PS3 PKG parsing works on real NPDRM packages.** The PS4 `PFS0` magic does not appear in PS3 PKGs, and the PS3 header
is 128 bytes. Discovery reuses the header, decrypt and PARAM.SFO path that extraction uses, and reads only what it needs
rather than loading a multi-GB file. Tests that touch PKG parsing must use a PS3 PKG (`internal/pkg/pkgtest` builds
them), not a PS4 one.

**Anything crossing the Go to TypeScript boundary must map in Wails' binding generator.** It has no mapping for
`time.Time` and fails with "Not found: time.Time", so `activity.Entry.Ts` is an RFC3339 string.

## Shared archive layout with game-libs

PSNWDL and the standalone `game-libs` tool read and write one on-disk layout, so a library can be moved between them.
The README's "Archive layout and game-libs interoperability" section is the user-facing description. The rules a change
must keep:

- The two tools must not write the same archive at the same time. There is no automatic migration; old flat layouts are
  left in place and not scanned.
- Folder naming is fixed. There are no templates or rename controls; templates belong only to game-libs' imported source
  games.
- Publisher leaf filenames are kept as given. Version folders carry the metadata (`[TU-version]`, `[FW-version]`,
  `[TYPE-...]`, `[PART-n]`); packages with the same version stay distinct by filename or URL.
- A title folder is reused when it holds exactly one bracketed title ID; more than one match is an error. When a
  download is enqueued, an out-of-date folder is renamed in place to the current name (`layout.PlaceTitleDir`), unless a
  job for that title is active. The file watcher lets go of the folder for the rename (`watch.Unwatched`), since Windows
  refuses to rename a watched folder.
- The archive name is the TITLE of the game dump found by walking up from the title archive root: at each level,
  subfolders whose names contain the title ID are tried in sorted order, skipping `@`/`.` folders and links, and the
  first with a game `PARAM.SFO` for that ID wins. With no dump, the title in Sony's update listing is used
  (`layout.GameTitle`). A name is never taken from file names or RPCS3, and a missing one falls back to the bare `[ID]`.
  RPCS3's own display title is kept as it is.
- Each archive root keeps a `SHA1SUMS` (`internal/checksums`), shared with game-libs: a verified download is recorded, a
  folder rename moves its entries, and nothing re-hashes a recorded file.
- Sony archive versions omit leading zeros from the first component. Firmware requirements are normalized in the
  platform metadata parsers.
- Generated labels are portable: a colon becomes a hyphen with a space on each side, other reserved characters become
  hyphens, control characters become spaces, trademark symbols stay, dots and spaces are trimmed, Windows device names
  get a leading underscore, valid Unicode stays, and long labels are cut on character boundaries without losing the ID
  tag, metadata tags or source extension. The rules are the same on every host.
- Roots are rejected when they overlap each other, contain a link or reparse point, contain base-game data
  (`PARAM.SFO`), or overlap the RPCS3 game folder or `games.yml`. The same check runs at startup, on a Settings save and
  on an outside edit of `config.toml`. macOS' own `/var`, `/tmp` and `/etc` aliases are the only links allowed.
- `docs/sony-layout.json`, `docs/sony-name-vectors.json`, `docs/sony-title-names.json`, `docs/sony-game-title-walk.json`
  and `docs/sony-firmware-versions.json` are shared test vectors, mirrored in game-libs. `internal/layout` tests run
  them; change a vector in both repositories.

The reason for sharing is that the same archive is also maintained by game-libs, which verifies every package in the
current Sony set and tidies old layouts; PSNWDL owns downloads and the explicit RPCS3 install, and game-libs never
installs or touches emulator data.

## Refresh and state flow

There is no Refresh control and no periodic polling. Panes follow the files they show, through `internal/watch` and
`App.watchConfiguredPaths`, with a 500 ms quiet period so a copy or an install is one refresh. A pane that seems to need
a manual refresh means a path is missing from the watch targets.

| Change seen                                        | Effect                                                                                                                                                                       |
| -------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `config.toml` edited outside the app               | Loaded and applied like a Settings save; an invalid edit is ignored with an Activity warning; the app's own saves no-op                                                      |
| An effective archive root                          | `downloads:updated`; cached Download and Emulator row state is recomputed, with no PSN request                                                                               |
| `games.yml` or `dev_hdd0/game`                     | `rpcs3:changed`; local title state is reread, unavailable game folders are skipped without editing the RPCS3 list, and the server is asked only about titles new to the list |
| Startup, or Settings pointing at other RPCS3 paths | Full Emulator reconciliation: one PSN lookup per title                                                                                                                       |
| Emulator pane's Check button                       | Asks the server again about the loaded titles only; local files are not reread, and rows keep their state until answered                                                     |

The Check button exists because no file watch can see Sony publish an update. It replaced a Refresh button. Download
discovery runs only through Search. Download and Install actions work from the Emulator rows already loaded, and
Download results that match a Library file stay visible but disabled, updated reactively from the downloaded-library
store; a Library change must not become a fresh PSN search. PS3 title searches include DRM-free alternates only when
enabled in Downloader settings. The Library tree shows versions under title and region folders; folder labels show their
paths on hover, and Open browses the archive.

`SaveConfig` validates the RPCS3 and library paths only when they changed. It once validated them on every save, so a
stored path that no longer existed (RPCS3 moved or uninstalled) made every save fail, including unrelated ones.

## Interface decisions

- The queue is application-wide: Download and Emulator actions share one backend queue and one concurrency limit. A
  header flyout, left of Settings, shows active jobs only and drops them at a terminal state. History belongs to the
  Activity log. No pane embeds a queue table.
- Every subsystem narrates itself in the Activity console under one of four scopes (`psn`, `jobs`, `library`, `pkg`). A
  scope offered as a filter with no producer is a dead control, so a new long-running operation emits under the right
  scope.
- First paint reflects the saved config: `App.svelte` waits for `GetConfig()` before rendering and `main.ts` applies the
  theme before mount. Initializing the mode or theme in `onMount` caused a visible flash and a navigation bounce.
- Colors are semantic tokens defined once in `style.css`, so light and dark are separate designs rather than a mix.
  Primary buttons differ between themes on purpose: identical blue-with-white buttons in both were rejected.
- TLS verification defaults off (`network.verify_tls`) because several Sony endpoints serve certificates that fail
  desktop validation. A user can turn it on.
- Copy rules (what to call games, packages and title IDs, how empty states read) live in `frontend/AGENTS.md`.
- The window's place is followed in memory as it moves and written to `~/.psnwdl/window.toml` once, when the window
  closes or the app quits, so a crash or a forced quit leaves the one before, and a drag never rewrites `config.toml`.
  Only a place neither maximised, minimised nor full screen is taken, so a window closed maximised keeps the place it
  had before. Its screen is kept by name, since Wails' screen ID on Windows is a monitor handle that changes between
  runs. The window is created hidden and placed in Go once it reports `WindowRuntimeReady`, which `ApplicationStarted`
  does not wait for, before it is shown, so it never jumps: back on its screen, moved wholly onto that screen's work
  area and shrunk to fit it, but never below the 1280x720 the layout needs, if it is partly off it (a snapped window's
  invisible borders make it a little larger than the screen), or, when that screen is gone or the place is off it,
  centered on the primary screen at the largest of 1920x1080, 1600x900 and 1280x720 within 80% of its work area. On
  Wayland, where no app can read or set its position, only the size comes back, centered on its screen. A page that
  never reports ready still gets its window shown after 5 s. It is saved from the close hook, which runs before the
  window is destroyed; a listener runs beside the destroy and finds it gone. Move and resize listeners run beside each
  other, so each look at the window is numbered and one that arrives after a later one is dropped. Wails' `Maximise`
  lifts the least size and only its own `UnMaximise` puts it back, so a window that opens maximised puts it back at
  once.

## Build and release

- `VERSION` is the only hand-edited version. The frontend reads it, and `scripts/Sync-Version.ps1` writes Wails'
  committed platform metadata. A prerelease suffix stays in the app, Linux packages, tags and filenames; Windows and
  macOS numeric fields get the three-part core.
- Each toolchain version has one source that CI and the images read: `go.mod` (the `toolchain` line, and the Wails
  module version, which the `@wailsio/runtime` version must equal), `.node-version`, and `packageManager` in
  `frontend/package.json`. They were once pinned in several places and drifted: CI's Go differed from a developer's, and
  the two Go releases compress PNGs differently, so locally regenerated icons failed CI's generated-files check. Build
  `wails3` with the `go.mod` toolchain for the same reason.
- `scripts/Generate-Icons.ps1` is the single icon source. On Windows it regenerates `build/appicon.svg`, the PNG, the
  `.ico` and the `.icns`; the derived files are never edited by hand.
- Releases cover Windows and Linux on x64 and ARM64 and macOS on Apple Silicon, each on a native runner; the pipeline
  file and the README's "Versioning and release builds" have the steps and filenames. Each target is one job that tests,
  and on a release builds and packages, so a runner (macOS above all) is reserved once a run. A failed release or
  publish job can be rerun: the tag and the Chocolatey push are skipped when the first run made them. "Re-run all jobs"
  releases again only while the tag on this commit has no GitHub release; after that, the failed jobs are rerun. Scoop
  and Chocolatey publish after stable releases only.
- Linux targets the latest stable Debian and Rocky Linux majors (currently Debian 13 and Rocky 10). Binaries build on
  Ubuntu 24.04 because its glibc 2.39 is no newer than either target's. GTK4 and WebKitGTK 6.0 stay dynamically linked
  and Wails' cgo backend stays on for Linux and macOS; Windows builds with cgo off. A fully static desktop binary is not
  supported. Before raising the baseline, run `scripts/Test-LinuxCompatibility.sh` against both distros and check their
  GUI library versions. The script checks dependency and symbol resolution, not GUI behavior; the AppImage startup smoke
  test covers launch.
- The Alpine APK is a native musl build, not the Ubuntu binary repackaged. Wails does not expose its APK packager
  (`docs/upstream/wails-nfpm-apk.md`), so the task calls nFPM directly. Remove that workaround when a pinned Wails
  accepts `-format apk`.
- The AppImage bundles no GTK or WebKit libraries and runs on the system's.
- Distribution channels follow RPCS3's own footprint; `packaging/README.md` has the table and what is untested.

## Limits

- PS5 title updates are unsupported, and DLC is not covered.
- Sony's update endpoints are not documented; the PS4 and Vita lookups use a fixed HMAC key taken from PySN.
- Windows and macOS binaries are not code-signed or notarized, so SmartScreen and Gatekeeper warn. Release APKs are
  unsigned. The AUR recipe is generated but not published, since there is no maintainer account.
- Not exercised yet: the ARM64 runtime from an installed package, upgrades across application versions, and a clean
  install that pulls WebView2 as a dependency (`packaging/README.md`).

## Where it is headed

- Replace the direct nFPM call for the Alpine APK once the pinned Wails accepts `-format apk`; upstream gaps and their
  workarounds are tracked in `docs/upstream.md`.
- Publish the AUR packages once a maintainer account exists. Other channels stay deferred until RPCS3 uses them
  (`packaging/README.md`).
