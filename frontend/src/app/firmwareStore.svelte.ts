import { writable, get } from 'svelte/store'
import type * as psn from '../../bindings/PSNWDL/internal/psn'
import { ListFirmware } from '../../bindings/PSNWDL/app'
import { MODES, type Mode } from './types'

// Per-mode firmware cache, kept in a store so it survives page remounts.
// Entries expire after `ttlMs`.

const ttlMs = 2 * 60 * 1000

interface Cached {
  list: psn.FirmwareList
  fetchedAt: number
}

export const cache = writable<Partial<Record<Mode, Cached>>>({})

export const fetching = writable<Partial<Record<Mode, boolean>>>({})
const pending = new Map<Mode, Promise<void>>()

function fresh(c: Cached | undefined): c is Cached {
  return !!c && Date.now() - c.fetchedAt < ttlMs
}

/** Fetch the firmware list for `mode` unless a fresh one is cached. */
export async function ensureFirmware(mode: Mode, force = false): Promise<void> {
  if (!force && fresh(get(cache)[mode])) return
  const existing = pending.get(mode)
  if (existing) return existing
  fetching.update((value) => ({ ...value, [mode]: true }))
  const request = (async () => {
    try {
      const list = await ListFirmware(mode)
      if (!list) throw new Error(`Could not load firmware updates for ${MODES.find((option) => option.value === mode)?.label ?? mode}.`)
      cache.update((c) => ({ ...c, [mode]: { list, fetchedAt: Date.now() } }))
    } finally {
      fetching.update((value) => ({ ...value, [mode]: false }))
      pending.delete(mode)
    }
  })()
  pending.set(mode, request)
  return request
}

/** Takes the entry, not the mode, so a `$derived` tracks both cache and mode. */
export function ageOf(entry: Cached | null | undefined): string | null {
  if (!entry) return null
  const secs = Math.max(0, Math.round((Date.now() - entry.fetchedAt) / 1000))
  if (secs < 60) return `${secs}s ago`
  return `${Math.round(secs / 60)}m ago`
}

export type { Cached }
