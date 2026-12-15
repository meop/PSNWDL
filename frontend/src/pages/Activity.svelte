<script lang="ts">
  import { tick } from 'svelte'
  import EmptyState from '../components/EmptyState.svelte'
  import { activityEntries, clearActivityLog, formatLogLine, activityScopeLabel, activityEmptyMessage, ACTIVITY_SCOPE_LABELS as SCOPE_LABELS } from '../app/activityStore.svelte'

  interface Props {
    embedded?: boolean
  }

  let { embedded = false }: Props = $props()

  let logEntries = $derived($activityEntries)
  let selectedScope = $state<string>('all')
  let paused = $state(false)
  let logContainer = $state<HTMLElement | undefined>()

  async function clearLog() {
    await clearActivityLog(selectedScope)
  }

  function copyLog() {
    const text = filteredEntries.map(formatLogLine).join('\n')
    navigator.clipboard.writeText(text)
  }

  const SCOPE_OPTIONS = ['all', 'psn', 'jobs', 'library', 'pkg']


  let filteredEntries = $derived(
    logEntries.filter((entry) => selectedScope === 'all' || entry.scope === selectedScope)
  )

  $effect(() => {
    const entries = filteredEntries
    if (paused || !logContainer) return

    void tick().then(() => {
      if (!paused && logContainer && entries === filteredEntries) {
        logContainer.scrollTop = logContainer.scrollHeight
      }
    })
  })

  function formatTimestamp(ts: string): string {
    return new Date(ts).toLocaleTimeString()
  }

  const LEVEL_COLORS: Record<string, string> = {
    info: 'text-fg',
    warn: 'text-warn-fg',
    error: 'text-error-fg',
  }
</script>

<div class:page={!embedded} class:h-full={embedded} class:min-h-0={embedded} class:flex={embedded} class:flex-col={embedded}>
  <div class={embedded ? 'workbench-panel-head' : 'page-header flex items-center justify-between gap-3'}>
    <div class:workbench-panel-title={embedded}>
      <h1 class="{embedded ? '' : 'page-title'}">Activity</h1>
      <p class={embedded ? '' : 'mt-1 text-xs text-muted'}>View app activity</p>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <button onclick={() => (paused = !paused)} class="btn btn-secondary">
        {paused ? 'Resume scroll' : 'Pause scroll'}
      </button>
      <button onclick={clearLog} class="btn btn-secondary">Clear</button>
      <button onclick={copyLog} class="btn btn-secondary">Copy</button>
    </div>
  </div>

  <div class="{embedded ? 'border-b border-border px-3 py-2' : 'mb-3'} flex flex-wrap items-center gap-2">
    <span class="text-xs text-muted">Show</span>
    {#each SCOPE_OPTIONS as scope}
      <button
        onclick={() => (selectedScope = scope)}
        class="btn {selectedScope === scope ? 'btn-primary' : 'btn-secondary'}"
      >
        {SCOPE_LABELS[scope] ?? scope}
      </button>
    {/each}
  </div>

  {#if filteredEntries.length === 0}
    <div class={embedded ? 'min-h-0 flex-1 overflow-auto' : 'h-[calc(100vh-12rem)] overflow-auto'}>
      <EmptyState message={activityEmptyMessage(selectedScope)} />
    </div>
  {:else}
    <div
      bind:this={logContainer}
      class="{embedded ? 'min-h-0 flex-1 rounded-none border-0' : 'h-[calc(100vh-12rem)]'} overflow-y-auto rounded border border-border bg-inset p-3 text-xs font-normal"
    >
      {#each filteredEntries as entry, i (`${entry.ts}-${i}`)}
        <div class="mb-1 {LEVEL_COLORS[entry.level] ?? ''}">
          <span class="font-mono text-[0.6875rem] text-muted-soft">{formatTimestamp(entry.ts)}</span>
          <span class="font-mono text-[0.6875rem] text-muted-soft"> {activityScopeLabel(entry.scope)}</span>
          {#if entry.job_id}
            <span class="font-mono text-[0.6875rem] text-muted-soft"> [{entry.job_id}]</span>
          {/if}
          <span class="ml-1">{entry.message}</span>
        </div>
      {/each}
    </div>
  {/if}
</div>
