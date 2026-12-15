# AGENTS.md — notes for AI agents working on PSNWDL

This file orients future coding-agent iterations. Read it before editing. It captures the project's conventions, the
load-bearing invariants (do not break these), the verification gate, and the recurring failure modes a prior pass left
behind that we then had to clean up.

---

## The one command that defines "done"

```sh
pwsh ./scripts/Sync-Version.ps1
dprint check   # Markdown settings in dprint.json; dprint fmt fixes it
find . -name '*.go' -not -path './frontend/*' -print0 | xargs -0 gofmt -l   # must print nothing
go build ./...
go vet ./...
go test ./...
wails3 generate bindings -clean=true -ts
cd frontend && pnpm run build && pnpm run check && pnpm run test
cd .. && wails3 build
```

CI also runs `go test -race -coverprofile=coverage.out ./...` on Linux; run the Linux race check when changing
concurrent state (Windows requires a C compiler for `-race`). This mirrors CI's `validate` job — CI has a dedicated
"Verify Go formatting" step (`gofmt -l`) that `go build`/`go vet`/`go test` do **not** substitute for; a struct-tag
alignment change or similar can pass all three and still fail CI. Run `gofmt -l -w` on every `.go` file you touch, and
rerun the `gofmt -l` check above (repo-wide, not just the files you remember touching) as the last step before
committing.

A change is not finished until **all** of these pass, and `pnpm run check` reports **`0 errors and 0 warnings`**. The "0
warnings" part is non-negotiable — warnings accumulate into the visual/behavioral bugs this project was created to fix.
If you can't get to 0/0, say so explicitly rather than declaring success. After version, binding, or generated-asset
changes, `git diff --check` and `git diff --exit-code` after rerunning the relevant generator must also pass.

## Architecture in one paragraph

Wails v3 desktop app. **Backend = Go** (`app.go` + `internal/*`). **Frontend = Svelte 5 + TypeScript + Tailwind v4**
(`frontend/src/*`). The two halves meet only through Wails-generated bindings in `frontend/bindings/` — the frontend
never imports Go directly, and Go never imports frontend code. Every public method is `func (a *App) ...` in `app.go`;
events flow Go → frontend via `application.App.Event.Emit(name, payload)` and are subscribed with `Events.On(name,
...)`. After **any** change to a Go struct, service method, or registered event type, run `wails3 generate bindings
-clean=true -ts` from the module root to regenerate the TS models/bindings, then rebuild.

---

## Load-bearing invariants (breaking these is a regression)

1. **Only verified downloads enter the Library.** Keep bytes in a unique `.part` file until verified, then publish
   atomically without overwriting an existing file. **No download ever auto-installs.** Installing is always a separate
   explicit user click (`App.InstallLibraryPKGsPS3`) and only considers PKGs in PSNWDL's own Library. Do not re-add
   arbitrary-folder installation, an auto-install flag to `jobs.Request`/`Job`, or a post-verify install block in
   `queue.run`.

2. **Theming uses semantic tokens, never hardcoded colors.** All styling goes through `bg-surface`, `text-fg`,
   `border-border`, `bg-accent`, `text-accent-fg`, `bg-success-bg`/`text-success-fg`, etc., defined as CSS variables in
   `style.css` (`:root` = dark, `[data-theme='light']` = light) and exposed to Tailwind via `@theme inline`. **Do not**
   reintroduce `slate-900` / `bg-blue-600` / `text-white` etc. — that is exactly what caused the light/dark "weird mix."

3. **Accent buttons are theme-specific.** The user rejected identical blue-with-white primary buttons in both themes.
   Keep button colors routed through `--c-accent`, `--c-accent-hover`, and `--c-accent-fg`, and tune those tokens
   separately for dark and light mode.

4. **`pkg.parsePKGHeader` / `DiscoverPKGs` must handle real PS3 NPDRM PKGs.** The PS4 `PFS0` magic does **not** appear
   in PS3 PKGs. Discovery reuses the `ReadHeader` + `decryptRegion` + `findSFO` path that `Extract` uses, and never
   slurps the whole multi-GB file into memory. If you touch PKG parsing, test against an actual PS3 PKG, not a PS4 one.

5. **`activity.Entry.Ts` is a string (RFC3339), not `time.Time`.** Wails' model generator has no mapping for `time.Time`
   and exits non-zero with a noisy "Not found: time.Time". Any timestamp that crosses the Go→TS boundary must be a
   pre-formatted `string`.

6. **First paint must already reflect config.** `App.svelte` boot-gates on `GetConfig()` before rendering, and `main.ts`
   applies the theme before mount. Do not revert to initializing `mode`/theme inside `onMount` — that causes a visible
   flash + a nav bounce (PS3 → configured mode).

7. **Cross-platform by default.** Anything that shells out (`OpenFolder`, future process launches) must branch on
   `runtime.GOOS` (Windows `explorer` / macOS `open` / Linux `xdg-open`). Do not hardcode a Windows-only path.

8. **Subsystems emit to the activity console.** The four advertised scopes (`psn`, `jobs`, `library`, `pkg`) all have
   producers. If you add a new subsystem or a long-running operation, emit `activity.Infof/Warnf/Errorf` with the right
   scope so the Activity console narrates it. A scope offered as a filter chip with no producer is a dead UI element.

9. **Panes refresh from the files they show, and from Settings.** The backend (`internal/watch`, wired in
   `App.watchConfiguredPaths`) watches `config.toml`, effective title/firmware roots and the RPCS3 paths. A change to
   `config.toml` made outside the app is applied like a save from Settings. A Library change emits `downloads:updated`,
   and a `games.yml` or `dev_hdd0/game` change emits `rpcs3:changed`. Neither asks Sony anything: Library changes
   recompute cached Download/Emulator row state, and `rpcs3:changed` rereads `games.yml` and local title state, asking
   the server only about titles new to the list. It skips unavailable game folders without editing the RPCS3 list. The
   full Emulator reconciliation (one PSN lookup per title) runs at startup and when a Settings change points `games.yml`
   or `dev_hdd0/game` somewhere else. The Emulator pane's Check button asks the server again about the loaded titles,
   since no file watch can see Sony publish an update; it does not reread local files, and rows keep their state until
   their answer arrives. Download discovery runs only through Search. There is no Refresh control and no periodic
   polling; a pane that needs a refresh for local changes means a watched path is missing. Download and Install actions
   use the already-loaded Emulator rows.

10. **The queue is application-wide and has a header flyout.** Download and Emulator actions share one backend queue and
    one concurrency limit. The Queue button immediately left of Settings opens a dismissible flyout that shows only
    active jobs and removes them at terminal state. Keep history in the Activity log. Do not embed a queue table in any
    workbench pane.

11. **Library storage shares a contract with game-libs.** The fallback root is `~/.psnwdl/library/<mode>/@title` and
    `@firmware`. Settings has separate title_updates_dir and firmware_dir overrides for ps3/ps4/ps5/psvita under
    storage.platforms. Title packages use `Title [ID]/[TU-version]/original.pkg`; firmware uses
    `region/[FW-version]/original.PUP`. An unambiguous existing title folder found by bracketed ID is renamed in place
    to the current name when a download is enqueued (layout.PlaceTitleDir), unless a job for that title is active; the
    file watcher releases the folder for the rename (watch.Unwatched), since Windows refuses to rename a watched folder.
    Each archive root keeps SHA1SUMS (internal/checksums), shared with game-libs: a verified download's whole-file SHA-1
    is recorded, a folder rename moves its entries, and nothing re-hashes a recorded file. The archive name is the TITLE
    of the game dump found by walking up from the title archive root: at each level, subfolders whose names contain the
    title ID are tried in sorted order, skipping @/. folders and links, and the first with a game PARAM.SFO for that ID
    wins. With no dump, the title in Sony's update listing is used (layout.GameTitle, tested by the shared
    sony-game-title-walk vectors). Names are sanitized for filesystems (a colon becomes a hyphen with a space on each
    side); never taken from file names or RPCS3. Templates belong only to game-libs' imported source games. Keep
    trademark symbols in generated folders. Preserve publisher leaf names and the original RPCS3 display title. Read
    both TITLE/title metadata for human labels; missing names use one [ID] token. Every download, scan, watch, reconcile
    and install must use effective roots. No auto-migration or automatic installation. Reject overlapping roots,
    linked/reparse paths and base-game data in outputs. Test the shared JSON layout vectors and preserve all
    same-version packages identified by filename/URL. Normalize firmware requirements in the platform metadata parsers
    using the shared firmware version fixtures. Sony archive versions omit leading zeros from the first component. The
    Library tree shows versions under title and region folders. Folder labels expose paths on hover and Open actions
    browse the archive.

12. **Download results keep Library matches visible but disabled.** Matching is local and reactive against the
    downloaded-library store: completion makes the matching row non-interactive and deletion enables it again when that
    firmware/title result is currently loaded. Do not turn Library changes into fresh PSN searches. PS3 title searches
    include DRM-free alternates only when enabled in Downloader settings.

13. **Emulator updates use the playable version.** Compare Sony updates and stored packages with the newer of the
    registered game's version and its patch in RPCS3. Download queues missing newer packages. Install scans the
    registered games' archives and serializes extraction. The Emulator pane refreshes local status from cached Sony
    metadata. Completed archives stay in place.

14. **`VERSION` is the only hand-edited application version.** The frontend reads it directly. Run `pwsh
    ./scripts/Sync-Version.ps1` to update Wails' committed platform metadata. Prerelease suffixes stay in the app, Linux
    package metadata, tags, and filenames; Windows/macOS numeric-only fields use the three-part core. Do not hand-edit
    version strings elsewhere.

15. **The icon set has one design source.** `scripts/Generate-Icons.ps1` is canonical. On Windows it regenerates the
    reviewable `build/appicon.svg`, `build/appicon.png`, `build/windows/icon.ico`, and `build/darwin/icons.icns`. Do not
    independently edit the derived assets.

16. **Desktop releases cover the complete x64/ARM64 matrix.** The GitHub workflow builds Windows, Linux, and macOS for
    both architectures using native hosted runners. Keep signed-tag/changelog/release publishing aligned with the
    WinEnvEdit workflow and preserve prerelease detection from the `VERSION` suffix.

17. **Linux release compatibility targets Debian and Rocky Linux's latest stable major releases.** Build the glibc
    binaries on Ubuntu 24.04 (glibc 2.39), currently covering Debian 13 and Rocky Linux 10. Keep GTK4/WebKitGTK 6.0
    dynamically linked and the stable Wails cgo backend enabled on Linux/macOS; Windows builds disable cgo. Before
    raising the release baseline, run `scripts/Test-LinuxCompatibility.sh` against both target distros and check their
    GUI library versions. The script checks dependency/symbol resolution, not GUI behavior. General validation can use
    the latest runner; retain release-baseline coverage and the separate AppImage startup smoke test.

---

## Conventions

### Go

- Idiomatic Go; `gofmt` formatting. Table-driven tests where it makes sense.
- Runtime config/client snapshots are immutable and read under `cfgMu`. Clone incoming config maps before publishing
  them; callers may keep editing their copy.
- Errors are wrapped with `%w` and returned; never swallowed silently (`if err := f(); err == nil { ... }` was a real
  bug — don't repeat it).
- `internal/` packages should not import `app.go` (no circular deps). The App layer orchestrates; packages expose pure
  functions/structs.

### Frontend (Svelte 5 runes)

- Use **runes** (`$state`, `$derived`, `$effect`, `$props`) — not the legacy `let`/reactive-statement Svelte 4 syntax.
  Stores (`writable`/`derived`) are still fine for cross-component shared state (see `app/jobsStore.svelte.ts`).
- When a `$derived` depends on both a store and a rune (e.g. `mode` prop), read the store with `$` **inside** the
  `$derived` body — do not capture the rune into a separate store at the top of the script (that triggers
  `state_referenced_locally` and silently breaks reactivity).
- Prefer deriving filtered lists over `{#each}` with empty `{#if}` branches; Svelte lint flags the empty branches as
  warnings.
- Shared UI (`Loading`, `EmptyState`) lives in `components/` and is imported by pages — don't inline `<p>Loading…</p>`
  per page.

### UI copy

- Use games for RPCS3 entries, title IDs for Sony identifiers, and packages for stored files; reserve .pkg for actual
  filenames and format details.
- Preserve short control labels during copy cleanup. Activity filters use generic category names, without platform or
  service branding.
- Empty states briefly describe the current state; do not add workflow guidance unless requested. Keep initial, loading,
  no-results and failed states distinct. Activity empty states name the selected category and end with "yet."
- Empty placeholders render outside content-specific containers, so log styling does not leak into the shared EmptyState
  component.
- Pane descriptions explain their purpose without internal terms such as reconciliation, jobs, discovery or configured
  paths.

### Theming

- To add a new semantic color: add the variable to **both** `:root` and `[data-theme='light']` in `style.css`, then map
  it under `@theme inline` as `--color-<name>: var(--c-<name>)`. Components can then use `bg-<name>` etc.

---

## Recurring failure modes to watch for

These all happened in a prior pass and were fixed — they tend to recur:

- **Theme plumbing without the sweep.** Adding CSS variables + a theme store but not replacing the hardcoded `slate-*`
  classes in components. Result: dark looks fine, light is a broken mix. Always grep for `slate-|bg-blue-|…` after any
  theme change; expect zero hits.
- **Stubs that aren't wired.** A type/interface/store/component exists but no caller uses it (dead `aggregateStatus`,
  never-imported `<Loading>`, never-emitted activity scopes). Existence ≠ done. Grep for call sites.
- **Backend change without `wails3 generate bindings -clean=true -ts`.** The TS bindings go stale and the frontend
  compiles against ghosts. Always regenerate + rebuild.
- **`go test` passing declared as success.** Tests cover unit logic, not the wiring. A fully-built, type-checked,
  0-warning frontend + binding generation exit 0 is the real gate.
- **A struct field comment splits gofmt's tag-alignment group.** Inserting a doc comment between two fields of a struct
  (e.g. to explain one new field) re-partitions gofmt's column-alignment groups; `go build`/`go vet`/`go test` all pass
  while CI's formatting check fails. This shipped two broken CI runs before being caught. Run `gofmt -l -w` on the whole
  repo, not just files you remember editing, right before every push.
- **Platform assumptions.** Hardcoded `explorer`, hardcoded `~` expansion that only works in one shell, etc. Default to
  cross-platform.

---

## Where things live (quick lookup)

| You want to…                                  | Look at                                                                                                                                                                                                                                                |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Add a backend method the UI can call          | `app.go` (add `func (a *App)…`), then regenerate Wails 3 bindings                                                                                                                                                                                      |
| Add a download-related feature                | `internal/jobs/queue.go` + `types.go`                                                                                                                                                                                                                  |
| Change a PSN endpoint / add a console         | `internal/psn/` (`ps3.go`, `ps4.go`, `vita.go`, `firmware.go`)                                                                                                                                                                                         |
| Touch PKG parsing/extraction                  | `internal/pkg/` (`header.go`, `decrypt.go`, `extract.go`, `sfo.go`)                                                                                                                                                                                    |
| Change library reconciliation logic           | `internal/library/reconcile.go`                                                                                                                                                                                                                        |
| Refresh a pane when another file changes      | `App.watchConfiguredPaths` in `app.go` (targets) and `internal/watch`                                                                                                                                                                                  |
| Add a page                                    | `frontend/src/pages/`, register in `frontend/src/app/types.ts` and `App.svelte` visibility rules                                                                                                                                                       |
| Add a shared store                            | `frontend/src/app/*.svelte.ts`                                                                                                                                                                                                                         |
| Change colors / add a theme token             | `frontend/src/style.css`                                                                                                                                                                                                                               |
| Change the application version                | `VERSION`, then `scripts/Sync-Version.ps1`                                                                                                                                                                                                             |
| Change the application icon                   | `scripts/Generate-Icons.ps1`, then run it                                                                                                                                                                                                              |
| Change CI packaging/releases                  | `.github/workflows/pipeline.yaml`                                                                                                                                                                                                                      |
| Change the Go, Node, pnpm or Wails version    | One source each: `go.mod` (`toolchain` line; the Wails module version, plus `@wailsio/runtime` in `frontend/package.json`, which CI checks matches), `.node-version`, `packageManager` in `frontend/package.json`. CI and the Alpine image read these. |
| Test an `App` method without Sony or a window | `app_methods_test.go`: `startTestAppWith` + `fakePSN` (swapped in through `App.newPSN`), `pkgServer` for downloads, `internal/pkg/pkgtest` for real PS3 PKGs                                                                                           |

---

## Upstream tracking

Potential upstream gaps and their downstream workarounds are indexed in `docs/upstream.md`, with self-contained records
in `docs/upstream/`. A draft is not a commitment to file an issue: search the current upstream project first, because
the gap may already be reported or fixed. Keep resolved and never-filed records so later agents know when a workaround
can be removed.

Generated game labels must be portable on Windows, macOS and Linux: sanitize reserved characters/device names
automatically and fit component limits without cutting identity tags or source extensions. Keep valid Unicode and
publisher leaf filenames. Shared sony-name-vectors.json fixtures cover both implementations.
