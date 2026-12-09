<script lang="ts">
  import EmptyState from './EmptyState.svelte'
  import { CancelJob } from '../../bindings/PSNWDL/app'
  import type * as jobs from '../../bindings/PSNWDL/internal/jobs'
  import { activeJobsList } from '../app/jobsStore.svelte'
  import { formatSize } from '../app/format'

  let queueError = $state<string | null>(null)

  async function cancelJob(id: string) {
    queueError = null
    try {
      await CancelJob(id)
    } catch (e) {
      queueError = e instanceof Error ? e.message : String(e)
    }
  }

  function formatProgress(job: jobs.Job): string {
    if (!job.update?.size) return formatSize(job.downloaded)
    return `${formatSize(job.downloaded)} / ${formatSize(job.update.size)}`
  }

  function canCancel(job: jobs.Job): boolean {
    return ['queued', 'downloading', 'paused', 'resuming'].includes(String(job.state))
  }
</script>

<div class="max-h-[calc(100vh-8rem)] overflow-auto bg-surface">
  {#if $activeJobsList.length === 0}
    <div class="px-1 py-3 text-center"><EmptyState message="No active downloads." /></div>
  {:else}
    <div class="divide-y divide-border">
      {#each $activeJobsList as job (job.id)}
        <div class="grid grid-cols-[minmax(0,1fr)_auto_auto_auto] items-center gap-3 px-3 py-2 text-xs">
          <div class="min-w-0 truncate text-fg" title={job.title_name || job.title_id}>
            {job.title_name || job.title_id} <span class="font-mono text-muted-soft">v{job.update?.version}</span>
          </div>
          <span class="text-muted">{String(job.state).charAt(0).toUpperCase() + String(job.state).slice(1)}</span>
          <span class="text-muted">{formatProgress(job)}</span>
          {#if canCancel(job)}
            <button onclick={() => cancelJob(job.id)} class="btn btn-secondary">Cancel</button>
          {:else}
            <span></span>
          {/if}
        </div>
      {/each}
    </div>
  {/if}

  {#if queueError}
    <div class="border-t border-error/40 bg-error-bg px-3 py-2 text-xs text-error-fg">{queueError}</div>
  {/if}
</div>
