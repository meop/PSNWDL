# AGENTS.md

PSNWDL is a Wails v3 desktop app: Go backend (`app.go`, `internal/*`), Svelte 5 + TypeScript + Tailwind v4 frontend
(`frontend/`). The two meet only through the generated bindings in `frontend/bindings/`. Frontend work has its own rules
in `frontend/AGENTS.md`. Read `docs/DESIGN.md` before changing anything it covers (pointers below).

## Done means all of this passes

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

- `pnpm run check` must report `0 errors and 0 warnings`. If you cannot get there, say so rather than declaring success.
- CI also runs `go test -race -coverprofile=coverage.out ./...` on Linux. Run the Linux race check when changing
  concurrent state (Windows needs a C compiler for `-race`).
- After version, binding or generated-asset changes, `git diff --check` and `git diff --exit-code` must pass after
  rerunning the generator.
- `go build`, `go vet` and `go test` do not replace CI's separate `gofmt -l` step. Run `gofmt -l -w` on every `.go` file
  you touch, and rerun the repo-wide `gofmt -l` above as the last step before committing.
- `go test` passing is not the gate: tests cover unit logic, not wiring. A built, type-checked, 0-warning frontend and
  bindings generation exiting 0 are.

## Where the code misleads

- A doc comment between two struct fields splits gofmt's tag-alignment group. Build, vet and test pass, CI's gofmt step
  fails. This shipped two broken CI runs.
- After any change to a Go struct, an `App` method or an event type, rerun `wails3 generate bindings -clean=true -ts`
  and rebuild, or the frontend compiles against stale bindings. A struct field of type `time.Time` makes it fail with
  "Not found: time.Time"; use an RFC3339 string (`activity.Entry.Ts`).
- A type, store or component with no caller is not done (a dead `aggregateStatus`, a never-imported `<Loading>`, an
  activity scope with no producer). Grep for call sites.
- Anything that shells out (`OpenFolder`, future process launches) branches on `runtime.GOOS`: Windows `explorer`, macOS
  `open`, Linux `xdg-open`. No hardcoded Windows paths, no `~` expansion that works in one shell only. CI runs the Go
  tests on every platform shipped.
- Errors are wrapped with `%w` and returned, never swallowed. `if err := f(); err == nil { ... }` was a real bug.
- Clone incoming config maps before publishing a config; runtime snapshots are immutable and read under `cfgMu`.
- Testing an `App` method without Sony or a window: `app_methods_test.go` has `startTestAppWith` and `fakePSN` (swapped
  in through `App.newPSN`), `pkgServer` for downloads, and `internal/pkg/pkgtest` builds real PS3 PKGs. Test PKG parsing
  against a PS3 PKG, not a PS4 one.
- Generated game labels and archive folder names must stay portable on Windows, macOS and Linux; the shared
  `docs/sony-name-vectors.json` fixtures cover both implementations.

## Read docs/DESIGN.md first when changing

- Download, verify, install or the queue: "Invariants". Nothing installs automatically; do not add an auto-install flag
  to `jobs.Request`/`Job` or a post-verify install in `queue.run`. Emulator downloads compare the full server set, never
  only the highest version.
- Storage roots, folder naming or the Library scan: "Shared archive layout with game-libs". It is a contract with
  another tool: no auto-migration, no templates, and the shared JSON vectors are tested here and mirrored in game-libs.
- File watching, Emulator or Download pane refresh, config reload: "Refresh and state flow". No Refresh control, no
  polling; a pane that seems to need a refresh means a watched path is missing.
- Theme, first paint, the queue flyout or Activity scopes: "Interface decisions".
- Versions, icons, CI, packaging or the Linux baseline: "Build and release".

## Layout in three lines

- `app.go` holds every method the UI can call (`func (a *App)`); `internal/*` packages expose pure functions and
  structs.
- `internal/psn` Sony endpoints, `internal/jobs` queue, `internal/layout` + `internal/config` archive layout and roots,
  `internal/library` + `internal/rpcs3` reconciliation, `internal/pkg` PS3 PKG, `internal/watch` file watching.
- `frontend/src/{pages,app,components}`, `build/` and `.github/workflows/pipeline.yaml` for packaging.

## Single sources

- Application version: `VERSION` only, then `pwsh ./scripts/Sync-Version.ps1` for Wails' platform metadata. Prerelease
  suffixes stay in the app, Linux package metadata, tags and filenames; Windows/macOS numeric-only fields use the
  three-part core. Do not hand-edit version strings elsewhere.
- Go, Node, pnpm and Wails versions: `go.mod` (`toolchain` line; the Wails module version, which `@wailsio/runtime` in
  `frontend/package.json` must equal, as CI checks), `.node-version`, `packageManager` in `frontend/package.json`. CI
  and the Alpine image read these.
- Icons: `scripts/Generate-Icons.ps1` is canonical (on Windows it regenerates `build/appicon.svg`, `build/appicon.png`,
  `build/windows/icon.ico`, `build/darwin/icons.icns`). Do not edit the derived assets. Build `wails3` with the `go.mod`
  toolchain, since other Go releases write different PNG bytes and CI fails on the diff.

## Publishing

Releases follow the `git` skill: the version bump goes in the commit with the change, CI tags and publishes a version
that has no tag yet, a stable version from `main` and a pre-release version only from its `rc-<version>` branch.

- The version lives in `VERSION` (see Single sources).
- A stable release ships Windows, Linux and macOS builds for x64 and ARM64 from native runners, `SHA256SUMS` with a
  detached GPG signature, and an AUR-ready `psnwdl-bin` source package. Scoop and Chocolatey are published after stable
  releases only; a pre-release skips them.
- Keep signed-tag, changelog and release publishing aligned with the WinEnvEdit workflow.
- Linux release builds stay on Ubuntu 24.04 (glibc 2.39), covering Debian 13 and Rocky Linux 10, with GTK4/WebKitGTK 6.0
  dynamically linked and the Wails cgo backend on for Linux/macOS (Windows builds disable cgo). Before raising the
  baseline, run `scripts/Test-LinuxCompatibility.sh` against both distros and check their GUI library versions. Keep the
  AppImage startup smoke test.

## Upstream tracking

Potential upstream gaps and their downstream workarounds are indexed in `docs/upstream.md`, with self-contained records
in `docs/upstream/`. A draft is not a commitment to file an issue: search the current upstream project first, because
the gap may already be reported or fixed. Keep resolved and never-filed records so later agents know when a workaround
can be removed.
