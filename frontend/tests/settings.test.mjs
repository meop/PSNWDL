import { test } from 'node:test'
import assert from 'node:assert/strict'
import { settingsWriter } from '../src/app/settingsWriter.ts'

test('queued edits preserve preceding settings changes', async () => {
  let current = { theme: 'system', retries: 3 }
  const saved = []
  let release
  const gate = new Promise((resolve) => { release = resolve })
  const write = settingsWriter(() => current, async (next) => {
    if (saved.length === 0) await gate
    saved.push(next)
  }, (next) => { current = next })
  const theme = write((cfg) => ({ ...cfg, theme: 'dark' }))
  const retries = write((cfg) => ({ ...cfg, retries: 5 }))
  release()
  await Promise.all([theme, retries])
  assert.deepEqual(saved, [{ theme: 'dark', retries: 3 }, { theme: 'dark', retries: 5 }])
  assert.deepEqual(current, { theme: 'dark', retries: 5 })
})

test('a rejected save leaves settings intact and allows the next correction', async () => {
  let current = { path: 'original', retries: 3 }
  const write = settingsWriter(() => current, async (next) => {
    if (next.path === 'invalid') throw new Error('invalid path')
  }, (next) => { current = next })
  const invalid = write((cfg) => ({ ...cfg, path: 'invalid' }))
  const correction = write((cfg) => ({ ...cfg, retries: 4 }))
  await assert.rejects(invalid, /invalid path/)
  await correction
  assert.deepEqual(current, { path: 'original', retries: 4 })
})
