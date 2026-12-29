import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'

const keys = (key, mods = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...mods })

test('settings and find take Cmd on macOS and Ctrl elsewhere, and Escape closes on both', async () => {
  const server = await createServer({ configFile: false, server: { middlewareMode: true, watch: null, hmr: false }, appType: 'custom' })
  try {
    const { shortcut } = await server.ssrLoadModule('/src/app/shortcuts.ts')
    assert.equal(shortcut(keys(',', { metaKey: true }), true), 'settings')
    assert.equal(shortcut(keys(',', { ctrlKey: true }), false), 'settings')
    assert.equal(shortcut(keys('f', { metaKey: true }), true), 'find')
    assert.equal(shortcut(keys('F', { ctrlKey: true }), false), 'find')
    assert.equal(shortcut(keys('Escape'), true), 'close')
    assert.equal(shortcut(keys('Escape'), false), 'close')
    assert.equal(shortcut(keys(',', { ctrlKey: true }), true), null)
    assert.equal(shortcut(keys(',', { metaKey: true }), false), null)
    assert.equal(shortcut(keys('f', { ctrlKey: true, shiftKey: true }), false), null)
    assert.equal(shortcut(keys('Escape', { shiftKey: true }), false), null)
    assert.equal(shortcut(keys('f'), false), null)
  } finally {
    await server.close()
  }
})
