import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'
import { mkdtempSync, mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'

const script = fileURLToPath(new URL('../scripts/check-bundle.mjs', import.meta.url))
function check(pages) {
  const dir = mkdtempSync(join(tmpdir(), 'vuad-bundle-'))
  try {
    mkdirSync(join(dir, '.next'))
    for (const file of new Set(Object.values(pages).flat())) {
      writeFileSync(join(dir, '.next', file), randomBytes(60 * 1024))
    }
    writeFileSync(join(dir, '.next/app-build-manifest.json'), JSON.stringify({ pages }))
    return spawnSync(process.execPath, [script], { cwd: dir, encoding: 'utf8' })
  } finally { rmSync(dir, { recursive: true, force: true }) }
}
test('fails when root layout plus page exceed the budget', () => {
  assert.equal(check({ '/layout': ['root.js'], '/[slug]/page': ['page.js'] }).status, 1)
})
test('includes layouts inside route groups and nested dynamic segments', () => {
  assert.equal(check({ '/(shop)/[slug]/layout': ['shop.js'], '/(shop)/[slug]/[album]/page': ['page.js'] }).status, 1)
})
test('counts shared chunks once and excludes sibling layouts', () => {
  assert.equal(check({ '/layout': ['shared.js'], '/a/layout': ['shared.js'], '/a/page': ['shared.js'], '/ab/layout': ['other.js'] }).status, 0)
})
test('rejects an empty manifest', () => { assert.equal(check({}).status, 1) })
