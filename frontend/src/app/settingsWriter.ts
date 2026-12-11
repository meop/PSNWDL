// Apply each edit to the latest saved settings, including earlier queued edits.
// A failed save must not prevent later corrections from being submitted.
export function settingsWriter<T>(read: () => T, save: (next: T) => Promise<void>, applied: (next: T) => void) {
  let pending = Promise.resolve()
  return (update: (current: T) => T): Promise<void> => {
    const operation = pending.then(async () => {
      const next = update(read())
      await save(next)
      applied(next)
    })
    pending = operation.catch(() => {})
    return operation
  }
}
