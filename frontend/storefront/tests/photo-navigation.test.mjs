import assert from 'node:assert/strict'
import fs from 'node:fs'
import test from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'

// Keep the async viewer unmounted to exercise clicks while its chunk loads.
test('repeated photo clicks while viewer loads create one history entry and cancel closes it', () => {
  const hooks = []
  let cursor = 0
  const location = { pathname: '/shop/album', search: '' }
  const history = ['']
  const update = (url) => { location.search = new URL(url, 'https://example.test').search }
  const exports = {}
  const source = fs.readFileSync(new URL('../components/PhotoGrid.tsx', import.meta.url), 'utf8')
  vm.runInNewContext(ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX } }).outputText, {
    exports, location, URLSearchParams,
    history: {
      pushState: (_, __, url) => { history.push(url); update(url) },
      replaceState: (_, __, url) => { history[history.length - 1] = url; update(url) },
      back: () => { history.pop(); update(history.at(-1)) },
    },
    require(name) {
      if (name === 'react/jsx-runtime') return { jsx: (type, props) => ({ type, props }), jsxs: (type, props) => ({ type, props }) }
      if (name === 'lucide-react') return { ImageOff: 'ImageOff' }
      if (name === 'react') return {
        useState(value) {
          const i = cursor++
          hooks[i] ??= { value: typeof value === 'function' ? value() : value }
          return [hooks[i].value, (next) => { hooks[i].value = typeof next === 'function' ? next(hooks[i].value) : next }]
        },
        useRef(value) { const i = cursor++; return hooks[i] ??= { current: value } },
        useCallback: (fn) => fn,
        useEffect() {},
      }
      throw Error(name)
    },
  })
  const photos = ['first', 'second'].map((id) => ({ id, caption: id, urls: { small: '/small.webp', medium: '/medium.webp' } }))
  function render() {
    cursor = 0
    return exports.PhotoGrid({ photos, total: 2, perPage: 60, shop: {}, albumTitle: 'Album', source: {} })
  }
  const buttons = (tree) => {
    if (Array.isArray(tree)) return tree.flatMap(buttons)
    if (!tree || typeof tree !== 'object') return []
    return [...(tree.type === 'button' ? [tree] : []), ...buttons(tree.props?.children)]
  }
  let focused
  const clickPhoto = (index) => buttons(render())[index].props.onClick({
    currentTarget: { focus: () => { focused = index } },
  })
  clickPhoto(0)
  assert.equal(focused, 0)
  clickPhoto(1)
  assert.equal(focused, 1)
  assert.equal(history.length, 2, 'only one viewer entry should be pushed')
  assert.equal(new URLSearchParams(location.search).get('p'), 'second')
  buttons(render()).find((button) => button.props.children === 'Отмена').props.onClick()
  assert.equal(history.length, 1)
  assert.equal(location.search, '')
})
