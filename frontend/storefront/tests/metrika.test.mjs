import assert from 'node:assert/strict'
import fs from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'

const source = fs.readFileSync(new URL('../components/YandexMetrika.tsx', import.meta.url), 'utf8')
const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText

function harness(response, initialConsent = 'accepted') {
  const hooks = []
  const scripts = []
  const fetches = []
  const effects = []
  let consent = initialConsent
  let cursor = 0
  let pathname = '/shop'
  const window = { location: { origin: 'https://example.test', search: '?email=private', hash: '#secret' } }
  const exports = {}
  const tracking = {}
  const globals = {
    exports, window,
    fetch: async (url) => { assert.equal(url, '/t'); fetches.push(url); return response },
    document: {
      querySelector: () => scripts[0] ?? null,
      createElement: () => ({}),
      head: { appendChild: (script) => scripts.push(script) },
    },
    require(name) {
      if (name === '@/lib/metrika') return tracking
      if (name === '@/lib/metrikaConsent') return { useMetrikaConsent: () => consent }
      if (name === 'next/navigation') return { usePathname: () => pathname }
      if (name === 'react') return {
        useEffect(fn, deps) {
          const i = cursor++
          if (!hooks[i] || deps.some((dep, n) => dep !== hooks[i].deps[n])) {
            effects.push(() => { hooks[i]?.cleanup?.(); hooks[i] = { deps, cleanup: fn() } })
          }
        },
      }
      throw Error(name)
    },
  }
  const trackingSource = fs.readFileSync(new URL('../lib/metrika.ts', import.meta.url), 'utf8')
  vm.runInNewContext(ts.transpileModule(trackingSource, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText, { ...globals, exports: tracking })
  vm.runInNewContext(code, globals)
  return {
    scripts, window, fetches,
    choose(value) { consent = value },
    render(path = pathname) { pathname = path; cursor = 0; exports.YandexMetrika(); effects.splice(0).forEach((fn) => fn()) },
    unmount() { hooks.forEach((hook) => hook?.cleanup?.()) },
  }
}
const settle = () => new Promise((resolve) => setImmediate(resolve))

test('Metrika stays off until acceptance and starts on the page where that happens', async () => {
  const h = harness({ status: 200, json: async () => ({ counterId: 123 }) }, null)
  h.render()
  await settle()
  h.render()
  assert.equal(h.fetches.length, 0)
  assert.equal(h.scripts.length, 0)

  h.choose('accepted')
  h.render('/pricing')
  await settle()
  h.render('/pricing')
  await settle()
  assert.equal(h.fetches.length, 1)
  assert.equal(h.scripts.length, 1)
  assert.equal(h.window.ym.a[1][2], 'https://example.test/pricing')
  h.unmount()
})

test('rejecting Metrika prevents configuration and scripts across navigation', async () => {
  const h = harness({ status: 200, json: async () => ({ counterId: 123 }) }, 'rejected')
  h.render()
  await settle()
  h.render('/privacy')
  await settle()
  assert.equal(h.fetches.length, 0)
  assert.equal(h.scripts.length, 0)
  h.unmount()
})

test('enabled analytics queues one init and sends only pathname on navigation', async () => {
  const h = harness({ status: 200, json: async () => ({ counterId: 123 }) })
  h.render()
  await settle()
  h.render()
  await settle()
  h.render('/shop/search')
  await settle()
  h.render('/shop/search')
  const calls = JSON.parse(JSON.stringify(h.window.ym.a))
  assert.equal(calls.filter((call) => call[1] === 'init').length, 1)
  assert.deepEqual(calls[0][2], { defer: true, webvisor: false, clickmap: false, trackLinks: false, disableYtm: true })
  assert.deepEqual(calls.filter((call) => call[1] === 'hit').map((call) => call[2]), ['https://example.test/shop', 'https://example.test/shop/search'])
  assert.equal(calls[2][3].referer, 'https://example.test/shop')
  assert.equal(h.scripts.length, 1)
  assert.equal(h.scripts[0].src, 'https://mc.yandex.ru/metrika/tag.js')
  assert.equal(h.scripts[0].async, true)
  h.unmount()
})

for (const [name, response] of [
  ['disabled', { status: 204 }],
  ['invalid counter', { status: 200, json: async () => ({ counterId: -1 }) }],
]) test(`${name} does not load analytics`, async () => {
  const h = harness(response)
  h.render()
  await settle()
  h.render()
  assert.equal(h.scripts.length, 0)
  assert.equal(h.window.ym, undefined)
  h.unmount()
})

test('unmount before configuration arrives does not initialize analytics', async () => {
  let respond
  const h = harness(new Promise((resolve) => { respond = resolve }))
  h.render()
  await settle()
  assert.equal(h.fetches.length, 1)
  h.unmount()
  respond({ status: 200, json: async () => ({ counterId: 123 }) })
  await settle()
  assert.equal(h.scripts.length, 0)
  assert.equal(h.window.ym, undefined)
})
