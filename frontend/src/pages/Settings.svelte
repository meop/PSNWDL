<script lang="ts">
  import { onMount } from 'svelte'
  import {
    AutoDetectGamesYML,
    ConfigFilePath,
    GetConfig,
    PickDirectory,
    PickGamesYML,
    SaveConfig,
    ValidateSettingsPath,
  } from '../../bindings/PSNWDL/app'
  import { Events } from '@wailsio/runtime'
  import * as config from '../../bindings/PSNWDL/internal/config'
  import { MODES } from '../app/types'
  import { theme } from '../app/theme.svelte'
  import Loading from '../components/Loading.svelte'
  import { libraryState as emulatorState } from '../app/libraryStore.svelte'

  let cfg = $state<config.Config | null>(null)
  let configPath = $state('')
  let libraryDirInput = $state('')
  let libraryDirError = $state('')
  let platformInputs = $state<Record<string, { title_updates_dir: string; firmware_dir: string }>>({})
  let platformErrors = $state<Record<string, string>>({})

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
    platformErrors[key] = value ? await validatePath('storage', value) : ''
    if (platformErrors[key]) return
    const paths = new config.PlatformStorage({ ...cfg.storage.platforms?.[mode], [field]: value })
    platformErrors[key] = await applyConfig(new config.Config({ ...cfg, storage: { ...cfg.storage, platforms: { ...cfg.storage.platforms, [mode]: paths } } }))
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

  // config:updated also reports edits made to config.toml outside the app.
  // Fields whose saved value changed show the new value; the rest keep what
  // is being typed.
  $effect(() => {
    const off = Events.On('config:updated', ({ data: next }) => {
      const prev = cfg
      if (next) loadPlatformInputs(next, prev ?? undefined)
      if (!prev || !next) return
      if (next.storage.library_dir !== prev.storage.library_dir) {
        libraryDirInput = next.storage.library_dir
        libraryDirError = ''
      }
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
    const [nextCfg, nextConfigPath, nextDetectedGamesYML] = await Promise.all([
      GetConfig(),
      ConfigFilePath(),
      AutoDetectGamesYML(),
    ])

    loadPlatformInputs(nextCfg)
    configPath = nextConfigPath
    libraryDirInput = nextCfg.storage.library_dir
    libraryDirError = ''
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

    // Flag stored paths that no longer exist, so a stale value is visible
    // instead of looking like a saved, working setting.
    if (gamesYMLInput) gamesYMLError = await validatePath('games_yml', gamesYMLInput)
    if (hdd0Input) hdd0Error = await validatePath('hdd0_game', hdd0Input)
  }

  // applyConfig saves next and returns '' on success, or the error message.
  async function applyConfig(next: config.Config): Promise<string> {
    try {
      await SaveConfig(next)
    } catch (e) {
      const message = e instanceof Error ? e.message : String(e)
      saveError = `Settings not saved: ${message}`
      return message
    }
    saveError = ''
    cfg = next
    emulatorState.cfg = next
    emulatorState.gamesYMLInput = next.rpcs3.games_yml
    emulatorState.hdd0Input = next.rpcs3.hdd0_game
    return ''
  }

  async function setUI<K extends keyof config.UI>(field: K, value: config.UI[K]) {
    if (!cfg) return
    if (await applyConfig(new config.Config({ ...cfg, ui: { ...cfg.ui, [field]: value } }))) return

    if (field === 'theme') {
      theme.set(value as any)
    }
  }

  async function setNetwork<K extends keyof config.Network>(field: K, value: config.Network[K]) {
    if (!cfg) return
    await applyConfig(
      new config.Config({ ...cfg, network: { ...cfg.network, [field]: value } })
    )
  }

  async function commitLibraryDir() {
    if (!cfg || libraryDirInput === cfg.storage.library_dir) return
    const newDir = libraryDirInput
    libraryDirError = await validatePath('library', newDir)
    if (libraryDirError) return
    libraryDirError = await applyConfig(
      new config.Config({
        ...cfg,
        storage: { ...cfg.storage, library_dir: newDir },
      })
    )
    if (!libraryDirError) libraryDirInput = cfg.storage.library_dir
  }

  async function browseLibraryDir() {
    if (!cfg) return
    const picked = await PickDirectory('Select PSNWDL library folder', libraryDirInput || cfg.storage.library_dir)
    if (!picked) return
    libraryDirInput = picked
    await commitLibraryDir()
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
    gamesYMLError = await validatePath('games_yml', gamesYMLInput)
    if (gamesYMLError) return
    gamesYMLError = await applyConfig(
      new config.Config({
        ...cfg,
        rpcs3: { ...cfg.rpcs3, games_yml: gamesYMLInput },
      })
    )
  }

  async function browseHDD0Game() {
    if (!cfg) return
    const picked = await PickDirectory('Select dev_hdd0/game folder', hdd0Input)
    if (!picked) return
    hdd0Input = picked
    await commitHDD0Game()
  }

  async function commitHDD0Game() {
    if (!cfg || hdd0Input === cfg.rpcs3.hdd0_game) return
    hdd0Error = await validatePath('hdd0_game', hdd0Input)
    if (hdd0Error) return
    hdd0Error = await applyConfig(
      new config.Config({
        ...cfg,
        rpcs3: { ...cfg.rpcs3, hdd0_game: hdd0Input },
      })
    )
  }

  function parentDir(path: string): string {
    if (!path) return ''
    const normalized = path.replaceAll('\\', '/')
    const idx = normalized.lastIndexOf('/')
    return idx > 0 ? path.slice(0, idx) : ''
  }

  async function validatePath(kind: 'library' | 'games_yml' | 'hdd0_game' | 'storage', path: string): Promise<string> {
    try {
      await ValidateSettingsPath(kind, path)
      return ''
    } catch (e) {
      return invalidPathMessage(kind)
    }
  }

  function invalidPathMessage(kind: 'library' | 'games_yml' | 'hdd0_game' | 'storage'): string {
    if (kind === 'games_yml') return 'Choose an existing file named games.yml'
    if (kind === 'hdd0_game') return 'Choose an existing dev_hdd0/game folder'
    return 'Choose a valid folder path'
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
  <h1 class="mb-4 page-title">Settings</h1>

  {#if !cfg}
    <Loading />
  {:else}
    <div class="space-y-6">
      {#if saveError}
        <p class="text-sm text-error-fg" role="alert">{saveError}</p>
      {/if}
      <section>
        <h2 class="mb-2 text-sm font-medium text-fg">Config</h2>
        <div class="panel p-4">
          <div class="grid grid-cols-[13rem_1fr] items-center gap-x-4 gap-y-2 text-sm">
            <div class="text-muted">Path</div>
            <div class="break-all font-mono text-fg">{configPath}</div>
          </div>
        </div>
      </section>

      <section>
        <h2 class="mb-2 text-sm font-medium text-fg">Interface</h2>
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

            <label for="default-download" class="pt-1 text-muted">Default download</label>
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
        <h2 class="mb-2 text-sm font-medium text-fg">Network</h2>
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
            <span class="pt-1 text-xs text-muted-soft">Connection and response-header timeout</span>

            <label for="verify-tls" class="pt-1 text-muted">Verify TLS</label>
            <div class="pt-1">
              <input
                id="verify-tls"
                type="checkbox"
                bind:checked={verifyTLS}
                onchange={commitVerifyTLS}
              />
            </div>
            <span class="pt-1 text-xs text-muted-soft">May fail with some Sony update endpoints</span>
          </div>
        </div>
      </section>

      <section>
        <h2 class="mb-2 text-sm font-medium text-fg">Storage</h2>
        <div class="panel p-4">
          <div class="grid grid-cols-[13rem_12rem_1fr] items-start gap-x-4 gap-y-4 text-sm">
            <label for="library-dir" class="pt-1 text-muted">Library</label>
            <div class="col-span-2 min-w-0">
              <div class="flex gap-2">
                <input
                  id="library-dir"
                  bind:value={libraryDirInput}
                  oninput={() => (libraryDirError = '')}
                  onchange={commitLibraryDir}
                  class="input min-w-0 flex-1 px-2 py-1 font-mono text-sm"
                  class:invalid-input={libraryDirError}
                />
                <button onclick={browseLibraryDir} class="btn btn-secondary">Browse</button>
              </div>
            </div>
            <span></span>
            <span class="col-span-2 pt-1 text-xs {libraryDirError ? 'text-error-fg' : 'text-muted-soft'}">
              {libraryDirError || 'Default library root; platform folders below can override it'}
            </span>
          </div>
        </div>
        <div class="mt-3 space-y-3">
          {#each MODES as platform (platform.value)}
            {#if platformInputs[platform.value]}
              <div class="panel p-4">
                <h3 class="mb-3 text-sm font-medium">{platform.label} downloads</h3>
                <div class="space-y-3">
                  {#each ['title_updates_dir', 'firmware_dir'] as field}
                    {@const kind = field as 'title_updates_dir' | 'firmware_dir'}
                    {@const key = `${platform.value}-${kind}`}
                    <div>
                      <label for={key} class="mb-1 block text-xs text-muted">{kind === 'title_updates_dir' ? 'Title updates' : 'Firmware'}</label>
                      <div class="flex gap-2">
                        <input id={key} class="input min-w-0 flex-1 px-2 py-1 font-mono text-sm" class:invalid-input={platformErrors[key]}
                          bind:value={platformInputs[platform.value][kind]}
                          placeholder={`Default: ${cfg.storage.library_dir}/${platform.value}/${kind === 'title_updates_dir' ? '@updates' : '@firmware'}`}
                          oninput={() => (platformErrors[key] = '')} onchange={() => commitPlatform(platform.value, kind)} />
                        <button onclick={() => browsePlatform(platform.value, kind)} class="btn btn-secondary">Browse</button>
                      </div>
                      {#if platformErrors[key]}<p class="mt-1 text-xs text-error-fg">{platformErrors[key]}</p>{/if}
                    </div>
                  {/each}
                </div>
              </div>
            {/if}
          {/each}
          <p class="text-xs text-muted-soft">Leave a path blank to use the default. Title and firmware folders must be separate. Saving paths does not move existing downloads.</p>
        </div>
      </section>

      <section>
        <h2 class="mb-2 text-sm font-medium text-fg">Emulator</h2>
        <div class="space-y-3">
          <div>
            <div class="mb-2 text-xs font-semibold uppercase tracking-wide text-muted-soft">RPCS3</div>
            <div class="panel p-4">
              <div class="grid grid-cols-[13rem_12rem_1fr] items-start gap-x-4 gap-y-4 text-sm">
                <label for="games-yml" class="pt-1 text-muted">games.yml</label>
                <div class="col-span-2 flex min-w-0 gap-2">
                  <input
                    id="games-yml"
                    bind:value={gamesYMLInput}
                    oninput={() => (gamesYMLError = '')}
                    onchange={commitGamesYML}
                    class="input min-w-0 flex-1 px-2 py-1 font-mono text-sm"
                    class:invalid-input={gamesYMLError}
                  />
                  {#if detectedGamesYML && gamesYMLInput !== detectedGamesYML}
                    <button onclick={useDetectedGamesYML} class="btn btn-secondary">Use detected</button>
                  {/if}
                  <button onclick={browseGamesYML} class="btn btn-secondary">Browse</button>
                </div>
                <span></span>
                <span class="col-span-2 pt-1 text-xs {gamesYMLError ? 'text-error-fg' : 'text-muted-soft'}">
                  {gamesYMLError || 'Game list file for emulator titles'}
                </span>

                <label for="hdd0-game" class="pt-1 text-muted">dev_hdd0/game</label>
                <div class="col-span-2 flex min-w-0 gap-2">
                  <input
                    id="hdd0-game"
                    bind:value={hdd0Input}
                    oninput={() => (hdd0Error = '')}
                    onchange={commitHDD0Game}
                    class="input min-w-0 flex-1 px-2 py-1 font-mono text-sm"
                    class:invalid-input={hdd0Error}
                  />
                  <button onclick={browseHDD0Game} class="btn btn-secondary">Browse</button>
                </div>
                <span></span>
                <span class="col-span-2 pt-1 text-xs {hdd0Error ? 'text-error-fg' : 'text-muted-soft'}">
                  {hdd0Error || 'Game install folder for Library PKGs'}
                </span>
              </div>
            </div>
          </div>
        </div>
      </section>

    </div>
  {/if}
</div>

<style>
  :global(.invalid-input) {
    border-color: var(--c-error);
    background: var(--c-error-bg);
  }
</style>
