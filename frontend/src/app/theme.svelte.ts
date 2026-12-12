import { writable, get } from 'svelte/store'

export type Theme = 'system' | 'dark' | 'light'

const prefersDark = () =>
  typeof window !== 'undefined' &&
  window.matchMedia('(prefers-color-scheme: dark)').matches

export function resolveTheme(theme: Theme): 'dark' | 'light' {
  if (theme === 'system') return prefersDark() ? 'dark' : 'light'
  return theme
}

export function applyTheme(theme: Theme) {
  document.documentElement.setAttribute('data-theme', resolveTheme(theme))
}

/** The user's theme preference; 'system' follows the OS live. */
function createTheme() {
  const { subscribe, set } = writable<Theme>('system')

  let mediaMql: MediaQueryList | null = null
  let mediaHandler: (() => void) | null = null

  function trackSystem(current: Theme) {
    if (mediaMql && mediaHandler) {
      mediaMql.removeEventListener('change', mediaHandler)
      mediaMql = null
      mediaHandler = null
    }
    if (current !== 'system') return

    mediaMql = window.matchMedia('(prefers-color-scheme: dark)')
    mediaHandler = () => applyTheme('system')
    mediaMql.addEventListener('change', mediaHandler)
  }

  return {
    subscribe,
    set(value: Theme) {
      set(value)
      applyTheme(value)
      trackSystem(value)
    },
    current(): Theme {
      return get({ subscribe } as any)
    },
  }
}

export const theme = createTheme()
