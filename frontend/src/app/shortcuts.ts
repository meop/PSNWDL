export type Shortcut = 'settings' | 'find' | 'close'

type Keys = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey' | 'shiftKey'>

export const isMac = typeof navigator !== 'undefined' && /Mac/.test(navigator.platform)

/** Cmd on macOS and Ctrl elsewhere, as each OS's apps take Settings and Find */
export function shortcut(e: Keys, mac = isMac): Shortcut | null {
  const plain = !e.ctrlKey && !e.metaKey && !e.altKey && !e.shiftKey
  if (plain && e.key === 'Escape') return 'close'
  const primary = mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey
  if (!primary || e.altKey || e.shiftKey) return null
  if (e.key === ',') return 'settings'
  if (e.key.toLowerCase() === 'f') return 'find'
  return null
}
