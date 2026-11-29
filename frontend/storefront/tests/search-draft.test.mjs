import assert from 'node:assert/strict'
import test from 'node:test'
import fs from 'node:fs'
import { execFileSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import vm from 'node:vm'
import ts from 'typescript'

const file = new URL('../components/SearchForm.tsx', import.meta.url)
const source = process.env.QA_TEST_REF
  ? execFileSync('git', ['show', `${process.env.QA_TEST_REF}:frontend/storefront/components/SearchForm.tsx`], { cwd: fileURLToPath(new URL('..', import.meta.url)), encoding: 'utf8' })
  : fs.readFileSync(file, 'utf8')

function harness() {
  const storage = new Map()
  const timers = new Map()
  const routes = []
  const listeners = new Map()
  class ResetLink {
    closest(selector) { return selector === '[data-search-reset]' ? this : null }
  }
  const location = { pathname: '/shop', origin: 'http://localhost' }
  let sequence = 0
  let refs
  let effect
  const exports = {}
  const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX } }).outputText
  vm.runInNewContext(code, {
    exports, JSON, URL, location, Element: ResetLink,
    document: {
      addEventListener: (type, callback) => listeners.set(type, callback),
      removeEventListener: (type) => listeners.delete(type),
    },
    sessionStorage: { getItem: (key) => storage.get(key) ?? null, setItem: (key, value) => storage.set(key, value), removeItem: (key) => storage.delete(key) },
    window: { setTimeout: (fn) => { timers.set(++sequence, fn); return sequence }, clearTimeout: (id) => timers.delete(id) },
    require: (name) => {
      if (name === 'react') return { useRef: (value) => { const ref = { current: value }; refs.push(ref); return ref }, useEffect: (fn) => { effect = fn } }
      if (name === 'react/jsx-runtime') return { jsx: (type, props) => ({ type, props }), jsxs: (type, props) => ({ type, props }) }
      if (name === 'next/navigation') return { useRouter: () => ({ push: (url) => routes.push(['push', url]), replace: (url) => routes.push(['replace', url]) }) }
      if (name === 'lucide-react') return { X: 'X' }
      throw Error(name)
    },
  })
  return {
    storage, routes, timers,
    flush() { const pending = [...timers.values()]; timers.clear(); pending.forEach((fn) => fn()) },
    mount(initial, slug = 'shop', value = initial ?? '', pathname = initial ? `/${slug}/search` : `/${slug}`) {
      location.pathname = pathname
      refs = []
      const tree = exports.SearchForm({ slug, initial, from: `/${slug}` })
      const input = tree.props.children[0]
      const node = { value, focus() {}, setSelectionRange() {} }
      refs[0].current = node
      const setup = effect
      const cleanup = setup()
      return {
        node, cleanup, setup,
        type: (value) => input.props.onChange({ target: { value } }),
        submit: () => tree.props.onSubmit?.(),
        reset: (options) => listeners.get('click')?.({ button: 0, target: new ResetLink(), ...options }),
      }
    },
  }
}

test('native search submit cancels the pending live search', () => {
  const h = harness()
  const form = h.mount()
  form.type('A-003')
  form.submit()
  h.flush()
  assert.deepEqual(h.routes, [])
})

test('an ordinary reset link cancels the pending query change', () => {
  const h = harness()
  const form = h.mount('A-003')
  form.type('A-001')
  form.reset()
  h.flush()
  assert.deepEqual(h.routes, [])
})

test('opening a reset link in a new tab keeps the active tab search', () => {
  const h = harness()
  const form = h.mount('A-003')
  form.type('A-001')
  form.reset({ ctrlKey: true })
  h.flush()
  assert.deepEqual(h.routes, [['replace', '/shop/search?q=A-001&from=%2Fshop']])
})

test('text typed before hydration starts a search without submitting the form', () => {
  const h = harness()
  h.mount(undefined, 'shop', 'toyota')
  h.flush()
  assert.deepEqual(h.routes, [['push', '/shop/search?q=toyota&from=%2Fshop']])
})

test('clearing the server-rendered search field before hydration returns to the shop', () => {
  const h = harness()
  h.mount('toyota', 'shop', '')
  h.flush()
  assert.deepEqual(h.routes, [['replace', '/shop']])
})

test('typing during first search navigation survives remount and updates results', () => {
  const h = harness()
  const home = h.mount()
  home.type('ку')
  h.flush()
  home.type('курт')
  home.cleanup()
  const results = h.mount('ку')
  assert.equal(results.node.value, 'курт')
  h.flush()
  assert.equal(h.routes.at(-1)[0], 'replace')
  assert.equal(new URL(h.routes.at(-1)[1], 'http://localhost').searchParams.get('q'), 'курт')
})

test('editing the query does not replay it after opening an album from the results', () => {
  const h = harness()
  const results = h.mount('A-00')
  results.type('A-003')
  h.flush()
  assert.deepEqual(h.routes, [['replace', '/shop/search?q=A-003&from=%2Fshop']])

  results.cleanup()
  const album = h.mount(undefined, 'shop', '', '/shop/album')
  h.flush()
  assert.equal(album.node.value, '')
  assert.equal(h.routes.length, 1)
})

test('a draft is not replayed when a pending search is replaced by an album navigation', () => {
  const h = harness()
  const home = h.mount()
  home.type('A-003')
  h.flush()
  assert.equal(h.storage.get('search-focus'), '/shop/search')

  home.cleanup()
  const album = h.mount(undefined, 'shop', '', '/shop/album')
  h.flush()
  assert.equal(album.node.value, '')
  assert.equal(h.routes.length, 1)
})

test('StrictMode effect replay keeps the latest pending search', () => {
  const h = harness()
  h.storage.set('search-focus', '/shop/search')
  h.storage.set('search-draft:shop', 'курт')
  const results = h.mount('ку')
  results.cleanup()
  const cleanup = results.setup()
  h.flush()
  assert.equal(new URL(h.routes.at(-1)[1], 'http://localhost').searchParams.get('q'), 'курт')
  cleanup()
})

test('draft from another shop does not replace its search text', () => {
  const h = harness()
  h.storage.set('search-focus', '/shop/search')
  h.storage.set('search-draft:other', 'wrong shop')
  const results = h.mount('shirt')
  assert.equal(results.node.value, 'shirt')
  h.flush()
  assert.equal(h.routes.length, 0)
})

test('legacy unscoped draft does not replace the search text', () => {
  const h = harness()
  h.storage.set('search-focus', '/shop/search')
  h.storage.set('search-draft', JSON.stringify({ slug: 'shop', value: 'legacy draft' }))
  const results = h.mount('shirt')
  assert.equal(results.node.value, 'shirt')
  h.flush()
  assert.equal(h.routes.length, 0)
})
