export type Mode = 'ps3' | 'ps4' | 'ps5' | 'ps_vita'

export const MODES: { value: Mode; label: string }[] = [
  { value: 'ps3', label: 'PS3' },
  { value: 'ps_vita', label: 'PS Vita' },
  { value: 'ps4', label: 'PS4' },
  { value: 'ps5', label: 'PS5' },
]
