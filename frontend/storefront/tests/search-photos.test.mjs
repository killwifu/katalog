import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { test } from 'node:test'
import vm from 'node:vm'
import ts from 'typescript'
const require = createRequire(import.meta.url)
const jsx = (type, props) => ({ type, props })
function compile(file, imports, fetch) {
  const exports = {}
  const code = ts.transpileModule(readFileSync(new URL(file, import.meta.url), 'utf8'), {
    compilerOptions: { module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX },
  }).outputText
  vm.runInNewContext(code, { exports, process, fetch, require: (name) => {
    if (name === 'react/jsx-runtime') return { jsx, jsxs: jsx }
    if (name in imports) return imports[name]
    if (name.startsWith('@/components/')) return new Proxy({}, { get: (_, key) => key })
    return require(name)
  } })
  return exports
}
function nodes(tree) {
  if (Array.isArray(tree)) return tree.flatMap(nodes)
  return tree && typeof tree === 'object' ? [tree, ...nodes(tree.props?.children)] : []
}
const album = { id: 'album-id', slug: 'catalog', title: 'Куртки', parent_id: null, photo_count: 1 }
const photo = { id: 'photo-id', album_id: album.id, caption: 'Куртка QA-299', width: 800, height: 600, urls: { small: '/small.webp', medium: '/medium.webp', large: '/large.webp' } }
async function search(q, photos = [photo]) {
  const requests = []
  const fetch = async (url, options) => {
    requests.push({ url, options })
    const data = url.includes('/search?') ? { query: q, photos } : url.endsWith('/categories') ? [] : {
      shop: { id: 'shop-id', slug: 'shop', name: 'Shop', contacts: {}, msg_template: '' }, albums: [album], tabs: [], sections: [],
    }
    return { ok: true, status: 200, json: async () => data }
  }
  const api = compile('../lib/api.ts', {}, fetch)
  const page = compile('../app/[slug]/search/page.tsx', {
    '@/components/ShopHeader': { ShopHeader: 'ShopHeader', albumsWord: () => 'альбом' },
    '@/lib/api': api, '@/lib/links': { messageText: () => '' }, '@/lib/sort': { sortAlbums: a => a },
    'next/navigation': { notFound: () => { throw Error('not found') }, redirect: () => { throw Error('redirect') } },
  }, fetch)
  const tree = await page.default({ params: { slug: 'shop' }, searchParams: { q } })
  return { elements: nodes(tree), requests }
}
test('caption match renders a derivative linked to the exact photo even without an album title match', async () => {
  const { elements, requests } = await search('QA-299')
  assert.ok(elements.some(e => e.type === 'img' && e.props.src === '/small.webp'))
  assert.ok(elements.some(e => e.type === 'a' && e.props.href.endsWith('?p=photo-id')))
  assert.ok(!elements.some(e => e.type === 'EmptyState'))
  const request = requests.find(r => r.url.endsWith('/search?q=QA-299'))
  assert.equal(request.options.next.tags[0], 'shop:shop')
  assert.equal(request.options.next.revalidate, 60)
})
test('album title results remain available when photo search is empty', async () => {
  const { elements } = await search('Куртки', [])
  assert.equal(elements.find(e => e.type === 'AlbumGrid').props.albums[0].id, album.id)
})
test('no results shows empty state and does not render photos excluded by public API', async () => {
  const { elements } = await search('QA-299', [])
  assert.ok(elements.some(e => e.type === 'EmptyState'))
  assert.ok(!elements.some(e => e.type === 'img'))
})
test('long Unicode input does not split a surrogate pair into an invalid URL', async () => {
  const { requests } = await search('x' + '😀'.repeat(51), [])
  assert.equal(new URL(requests.find(r => r.url.includes('/search?')).url).searchParams.get('q'), 'x' + '😀'.repeat(51))
})
test('NUL characters do not reach the search API', async () => {
  const { requests } = await search('QA-\0' + '299', [])
  assert.ok(requests.some(r => r.url.endsWith('/search?q=QA-299')))
})
