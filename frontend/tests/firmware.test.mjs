import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'vite'

test('firmware requests keep platform-specific busy state and share duplicate requests', async () => {
  const requests = new Map()
  globalThis.__firmwareLookup = (mode) => new Promise((resolve, reject) => {
    assert.equal(requests.has(mode), false, `duplicate lookup for ${mode}`)
    requests.set(mode, { resolve, reject })
  })
  const server = await createServer({
    configFile: false,
    server: { middlewareMode: true, watch: null },
    appType: 'custom',
    plugins: [{
      name: 'fake-firmware-client', enforce: 'pre',
      resolveId(id) { if (id === '../../bindings/PSNWDL/app' || id.replaceAll('\\', '/').endsWith('/bindings/PSNWDL/app.ts')) return '\0firmware-client' },
      load(id) { if (id === '\0firmware-client') return 'export const ListFirmware = (mode) => globalThis.__firmwareLookup(mode)' },
    }],
  })
  let state
  let unsubscribe
  try {
    const firmware = await server.ssrLoadModule('/src/app/firmwareStore.svelte.ts')
    unsubscribe = firmware.fetching.subscribe((value) => { state = value })
    const ps3 = firmware.ensureFirmware('ps3', true)
    const ps4 = firmware.ensureFirmware('ps4', true)
    const duplicate = firmware.ensureFirmware('ps4', true)
    assert.equal(state.ps3, true)
    assert.equal(state.ps4, true)
    requests.get('ps3').resolve({ entries: [] })
    await ps3
    assert.equal(state.ps3, false)
    assert.equal(state.ps4, true)
    requests.get('ps4').resolve({ entries: [] })
    await Promise.all([ps4, duplicate])
    assert.equal(state.ps4, false)
    const failure = firmware.ensureFirmware('ps_vita', true)
    requests.get('ps_vita').reject(new Error('offline'))
    await assert.rejects(failure, /offline/)
    assert.equal(state.ps_vita, false)
    requests.delete('ps_vita')
    const retry = firmware.ensureFirmware('ps_vita', true)
    assert.equal(state.ps_vita, true)
    requests.get('ps_vita').resolve({ entries: [] })
    await retry
    assert.equal(state.ps_vita, false)
  } finally {
    unsubscribe?.()
    await server.close()
    delete globalThis.__firmwareLookup
  }
})
