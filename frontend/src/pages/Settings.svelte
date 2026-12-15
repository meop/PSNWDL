<script lang="ts">
  import { onMount } from 'svelte'
  import {
    AutoDetectGamesYML,
    DefaultArchiveRoots,
    GetConfig,
    PickDirectory,
    PickGamesYML,
    SaveConfig,
    ValidateSettingsPath,
  } from '../../bindings/PSNWDL/app'
  import { Events } from '@wailsio/runtime'
  import * as config from '../../bindings/PSNWDL/internal/config'
  import { MODES } from '../app/types'
  import { settingsWriter } from '../app/settingsWriter'
  import { theme } from '../app/theme.svelte'
  import Loading from '../components/Loading.svelte'
  import { libraryState as emulatorState } from '../app/libraryStore.svelte'

  let cfg = $state<config.Config | null>(null)
  let platformInputs = $state<Record<string, { title_updates_dir: string; firmware_dir: string }>>({})
  let platformErrors = $state<Record<string, string>>({})
  let defaultRoots = $state<Record<string, config.PlatformStorage | undefined>>({})

  $effect(() => {
    const libraryDir = cfg?.storage.library_dir
    if (libraryDir === undefined) return
    void DefaultArchiveRoots(libraryDir).then((roots) => {
      if (cfg?.storage.library_dir === libraryDir) defaultRoots = roots ?? {}
    })
  })

  function loadPlatformInputs(next: config.Config, previous?: config.Config) {
    for (const mode of MODES) {
      const value = next.storage.platforms?.[mode.value]
      const old = previous?.storage.platforms?.[mode.value]
      if (!previous || JSON.stringify(value) !== JSON.stringify(old)) {
        platformInputs[mode.value] = { title_updates_dir: value?.title_updates_dir ?? '', firmware_dir: value?.firmware_dir ?? '' }
      }
    }
  }

  async function commitPlatform(mode: string, field: 'title_updates_dir' | 'firmware_dir') {
    if (!cfg) return
    const key = `${mode}-${field}`
    const value = platformInputs[mode][field].trim()
    const error = value ? await validatePath('storage', value) : ''
    if (platformInputs[mode][field].trim() !== value) return
    platformErrors[key] = error
    if (error) return
    platformErrors[key] = await applyConfig((current) => {
      const paths = new config.PlatformStorage({ ...current.storage.platforms?.[mode], [field]: value })
      return new config.Config({ ...current, storage: { ...current.storage, platforms: { ...current.storage.platforms, [mode]: paths } } })
    })
  }

  async function browsePlatform(mode: string, field: 'title_updates_dir' | 'firmware_dir') {
    if (!cfg) return
    const selected = await PickDirectory('Select download folder', platformInputs[mode][field] || cfg.storage.library_dir)
    if (!selected) return
    platformInputs[mode][field] = selected
    await commitPlatform(mode, field)
  }
  let detectedGamesYML = $state('')
  let gamesYMLInput = $state('')
  let gamesYMLError = $state('')
  let hdd0Input = $state('')
  let hdd0Error = $state('')
  let parallelDownloads = $state(5)
  let retries = $state(3)
  let timeoutSeconds = $state(15)
  let verifyTLS = $state(false)
  let saveError = $state('')

  onMount(async () => {
    await hydrateSettings()
  })

  // Fields whose saved value changed show the new value; the rest keep what
  // is being typed.
  $effect(() => {
    const off = Events.On('config:updated', ({ data: next }) => {
      const prev = cfg
      if (next) loadPlatformInputs(next, prev ?? undefined)
      if (!prev || !next) return
      if (next.rpcs3.games_yml !== prev.rpcs3.games_yml) {
        gamesYMLInput = next.rpcs3.games_yml
        gamesYMLError = ''
      }
      if (next.rpcs3.hdd0_game !== prev.rpcs3.hdd0_game) {
        hdd0Input = next.rpcs3.hdd0_game
        hdd0Error = ''
      }
      parallelDownloads = next.network.parallel_downloads
      retries = next.network.retries
      timeoutSeconds = next.network.timeout_seconds
      verifyTLS = next.network.verify_tls
      cfg = next
    })
    return () => off()
  })

  async function hydrateSettings() {
    const [nextCfg, nextDetectedGamesYML] = await Promise.all([
      GetConfig(),
      AutoDetectGamesYML(),
    ])

    loadPlatformInputs(nextCfg)
    gamesYMLInput = nextCfg.rpcs3.games_yml
    gamesYMLError = ''
    hdd0Input = nextCfg.rpcs3.hdd0_game
    hdd0Error = ''
    parallelDownloads = nextCfg.network.parallel_downloads
    retries = nextCfg.network.retries
    timeoutSeconds = nextCfg.network.timeout_seconds
    verifyTLS = nextCfg.network.verify_tls
    detectedGamesYML = nextDetectedGamesYML
    saveError = ''
    cfg = nextCfg

    // Flag stored paths that no longer exist.
    if (gamesYMLInput) gamesYMLError = await validatePath('games_yml', gamesYMLInput)
    if (hdd0Input) hdd0Error = await validatePath('hdd0_game', hdd0Input)
  }

  const writeSettings = settingsWriter(
    () => cfg!,
    SaveConfig,
    (next) => {
      cfg = next
      emulatorState.cfg = next
      emulatorState.gamesYMLInput = next.rpcs3.games_yml
      emulatorState.hdd0Input = next.rpcs3.hdd0_game
    },
  )

  // Serialize patches so quick edits cannot overwrite a preceding save.
  async function applyConfig(update: (current: config.Config) => config.Config): Promise<string> {
    try {
      await writeSettings(update)
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e)
      saveError = `Settings not saved: ${message}`
      return message
    }
    saveError = ''
    return ''
  }

  async function setUI<K extends keyof config.UI>(field: K, value: config.UI[K]) {
    if (!cfg) return
    if (await applyConfig((current) => new config.Config({ ...current, ui: { ...current.ui, [field]: value } }))) return

    if (field === 'theme') {
      theme.set(value as any)
    }
  }

  async function setNetwork<K extends keyof config.Network>(field: K, value: config.Network[K]) {
    if (!cfg) return
    await applyConfig(
      (current) => new config.Config({ ...current, network: { ...current.network, [field]: value } })
    )
  }

  async function browseGamesYML() {
    if (!cfg) return
    const picked = await PickGamesYML(parentDir(gamesYMLInput))
    if (!picked) return
    gamesYMLInput = picked
    await commitGamesYML()
  }

  async function useDetectedGamesYML() {
    if (!detectedGamesYML) return
    gamesYMLInput = detectedGamesYML
    await commitGamesYML()
  }

  async function commitGamesYML() {
    if (!cfg || gamesYMLInput === cfg.rpcs3.games_yml) return
    const value = gamesYMLInput
    const error = value ? await validatePath('games_yml', value) : ''
    if (gamesYMLInput !== value) return
    gamesYMLError = error
    if (error) return
    gamesYMLError = await applyConfig(
      (current) => new config.Config({ ...current, rpcs3: { ...current.rpcs3, games_yml: value } })
    )
  }

  async function browseHDD0Game() {
    if (!cfg) return
    const picked = await PickDirectory('Select RPCS3 game packages folder', hdd0Input)
    if (!picked) return
    hdd0Input = picked
    await commitHDD0Game()
  }

  async function commitHDD0Game() {
    if (!cfg || hdd0Input === cfg.rpcs3.hdd0_game) return
    const value = hdd0Input
    const error = value ? await validatePath('hdd0_game', value) : ''
    if (hdd0Input !== value) return
    hdd0Error = error
    if (error) return
    hdd0Error = await applyConfig(
      (current) => new config.Config({ ...current, rpcs3: { ...current.rpcs3, hdd0_game: value } })
    )
  }

  function parentDir(path: string): string {
    if (!path) return ''
    const normalized = path.replaceAll('\\', '/')
    const idx = normalized.lastIndexOf('/')
    return idx > 0 ? path.slice(0, idx) : ''
  }

  async function validatePath(kind: 'games_yml' | 'hdd0_game' | 'storage', path: string): Promise<string> {
    try {
      await ValidateSettingsPath(kind, path)
      return ''
    } catch (e) {
      const label = kind === 'games_yml' ? 'Game list' : kind === 'hdd0_game' ? 'Game packages' : 'Update folder'
      const message = e instanceof Error ? e.message : String(e)
      return `${label}: ${message}`
    }
  }

  async function commitParallelDownloads() {
    if (!cfg || parallelDownloads === cfg.network.parallel_downloads) return
    if (parallelDownloads < 1 || parallelDownloads > 100) {
      parallelDownloads = cfg.network.parallel_downloads
      return
    }
    await setNetwork('parallel_downloads', parallelDownloads)
  }

  async function commitRetries() {
    if (!cfg || retries === cfg.network.retries) return
    if (retries < 0 || retries > 20) {
      retries = cfg.network.retries
      return
    }
    await setNetwork('retries', retries)
  }

  async function commitTimeoutSeconds() {
    if (!cfg || timeoutSeconds === cfg.network.timeout_seconds) return
    if (timeoutSeconds < 1 || timeoutSeconds > 300) {
      timeoutSeconds = cfg.network.timeout_seconds
      return
    }
    await setNetwork('timeout_seconds', timeoutSeconds)
  }

  async function commitVerifyTLS() {
    if (!cfg || verifyTLS === cfg.network.verify_tls) return
    await setNetwork('verify_tls', verifyTLS)
  }

  const THEMES = [
    { value: 'system', label: 'System' },
    { value: 'dark', label: 'Dark' },
    { value: 'light', label: 'Light' },
  ]
</script>

<div class="page">
  {#if !cfg}
    <Loading label="Loading settings…" />
  {:else}
    <div class="space-y-6">
      {#if saveError}
        <p class="text-sm text-error-fg" role="alert">{saveError}</p>
      {/if}
      <section>
        <h1 class="mb-2 page-title">Interface</h1>
        <div class="panel p-4">
          <div class="grid grid-cols-[13rem_12rem_1fr] items-start gap-x-4 gap-y-4 text-sm">
            <label for="theme" class="pt-1 text-muted">Theme</label>
            <div>
              <select
                id="theme"
                value={cfg.ui.theme}
                onchange={(e) => setUI('theme', e.currentTarget.value)}
                class="input w-full px-2 py-1 text-sm"
              >
                {#each THEMES as t (t.value)}
                  <option value={t.value}>{t.label}</option>
                {/each}
              </select>
            </div>
            <span></span>

            <label for="default-mode" class="pt-1 text-muted">Default mode</label>
            <div>
              <select
                id="default-mode"
                value={cfg.ui.default_mode}
                onchange={(e) => setUI('default_mode', e.currentTarget.value)}
                class="input w-full px-2 py-1 text-sm"
              >
                {#each MODES as m (m.value)}
                  <option value={m.value}>{m.label}</option>
                {/each}
              </select>
            </div>
            <span></span>

            <label for="default-download" class="pt-1 text-muted">Default update</label>
            <div>
              <select
                id="default-download"
                value={cfg.ui.default_download}
                onchange={(e) => setUI('default_download', e.currentTarget.value)}
                class="input w-full px-2 py-1 text-sm"
              >
                <option value="firmware">Firmware</option>
                <option value="title">Title</option>
              </select>
            </div>
            <span></span>
          </div>
        </div>
      </section>

      <section>
        <h1 class="mb-2 page-title">Downloader</h1>
        <div class="panel p-4">
          <div class="grid grid-cols-[13rem_12rem_1fr] items-start gap-x-4 gap-y-4 text-sm">
            <label for="parallel-downloads" class="pt-1 text-muted">Parallel downloads</label>
            <div>
              <input
                id="parallel-downloads"
                type="number"
                min="1"
                max="100"
                bind:value={parallelDownloads}
                onchange={commitParallelDownloads}
                class="input w-full px-2 py-1 text-sm"
              />
            </div>
            <span></span>

            <label for="retries" class="pt-1 text-muted">Retries</label>
            <div>
              <input
                id="retries"
                type="number"
                min="0"
                max="20"
                bind:value={retries}
                onchange={commitRetries}
                class="input w-full px-2 py-1 text-sm"
              />
            </div>
            <span></span>

            <label for="timeout-seconds" class="pt-1 text-muted">Timeout seconds</label>
            <div>
              <input
                id="timeout-seconds"
                type="number"
                min="1"
                max="300"
                bind:value={timeoutSeconds}
                onchange={commitTimeoutSeconds}
                class="input w-full px-2 py-1 text-sm"
              />
            </div>
            <span></span>

            <label for="include-drm-free" class="pt-1 text-muted">Include DRM-free updates</label>
            <div class="pt-1">
              <input
                id="include-drm-free"
                type="checkbox"
                checked={cfg.network.include_drm_free}
                onchange={(event) => setNetwork('include_drm_free', event.currentTarget.checked)}
              />
            </div>
            <span></span>

            <label for="verify-tls" class="pt-1 text-muted">Verify TLS</label>
            <div class="pt-1">
              <input
                id="verify-tls"
                type="checkbox"
                bind:checked={verifyTLS}
                onchange={commitVerifyTLS}
              />
            </div>
            <span></span>
          </div>
        </div>
      </section>

      <section>
        <h1 class="mb-2 page-title">Library</h1>
        <div class="space-y-3">
          {#each MODES as platform (platform.value)}
            {#if platformInputs[platform.value]}
              <div>
                <h2 class="mb-2 text-xs font-semibold tracking-wide text-muted-soft">{platform.label}</h2>
                <div class="panel p-4">
                  <div class="grid grid-cols-[13rem_12rem_1fr] items-start gap-x-4 gap-y-4 text-sm">
                    {#each ['firmware_dir', 'title_updates_dir'] as field}
                      {@const kind = field as 'firmware_dir' | 'title_updates_dir'}
                      {@const key = `${platform.value}-${kind}`}
                      <label for={key} class="pt-1 text-muted">{kind === 'firmware_dir' ? 'Firmware updates' : 'Title updates'}</label>
                      <div class="col-span-2 flex min-w-0 gap-2">
                        <input
                          id={key}
                          bind:value={platformInputs[platform.value][kind]}
                          placeholder={defaultRoots[platform.value]?.[kind] ?? ''}
                          oninput={() => (platformErrors[key] = '')}
                          onchange={() => commitPlatform(platform.value, kind)}
                          class="input path-input min-w-0 flex-1 px-2 py-1 font-mono text-sm"
                          class:invalid-input={platformErrors[key]}
                        />
                        <button onclick={() => browsePlatform(platform.value, kind)} class="btn btn-secondary">Browse</button>
                      </div>
                      {#if platformErrors[key]}
                        <span></span>
                        <span class="col-span-2 pt-1 text-xs text-error-fg">{platformErrors[key]}</span>
                      {/if}
                    {/each}
                  </div>
                </div>
              </div>
            {/if}
          {/each}
        </div>
      </section>

      <section>
        <h1 class="mb-2 page-title">Emulator</h1>
        <div class="space-y-3">
          <div>
            <h2 class="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-soft">RPCS3</h2>
            <div class="panel p-4">
              <div class="grid grid-cols-[13rem_12rem_1fr] items-start gap-x-4 gap-y-4 text-sm">
                <label for="games-yml" class="pt-1 text-muted">Game list</label>
                <div class="col-span-2 flex min-w-0 gap-2">
                  <input
                    id="games-yml"
                    placeholder="games.yml"
                    bind:value={gamesYMLInput}
                    oninput={() => (gamesYMLError = '')}
                    onchange={commitGamesYML}
                    class="input path-input min-w-0 flex-1 px-2 py-1 font-mono text-sm"
                    class:invalid-input={gamesYMLError}
                  />
                  {#if detectedGamesYML && gamesYMLInput !== detectedGamesYML}
                    <button onclick={useDetectedGamesYML} class="btn btn-secondary">Use detected</button>
                  {/if}
                  <button onclick={browseGamesYML} class="btn btn-secondary">Browse</button>
                </div>
                {#if gamesYMLError}
                  <span></span>
                  <span class="col-span-2 pt-1 text-xs text-error-fg">{gamesYMLError}</span>
                {/if}

                <label for="hdd0-game" class="pt-1 text-muted">Game packages</label>
                <div class="col-span-2 flex min-w-0 gap-2">
                  <input
                    id="hdd0-game"
                    placeholder="dev_hdd0/game"
                    bind:value={hdd0Input}
                    oninput={() => (hdd0Error = '')}
                    onchange={commitHDD0Game}
                    class="input path-input min-w-0 flex-1 px-2 py-1 font-mono text-sm"
                    class:invalid-input={hdd0Error}
                  />
                  <button onclick={browseHDD0Game} class="btn btn-secondary">Browse</button>
                </div>
                {#if hdd0Error}
                  <span></span>
                  <span class="col-span-2 pt-1 text-xs text-error-fg">{hdd0Error}</span>
                {/if}
              </div>
            </div>
          </div>
        </div>
      </section>

    </div>
  {/if}
</div>

<style>
  .path-input,
  .path-input::placeholder {
    font-size: 0.875rem;
    line-height: 1.25rem;
  }

  .path-input::placeholder {
    color: var(--c-muted-soft);
    opacity: 1;
  }

  :global(.invalid-input) {
    border-color: var(--c-error);
    background: var(--c-error-bg);
  }
</style>
