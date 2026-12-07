/**
 * Checks the menu language pack against the backend's seed data.
 *
 * menu.ts is the one file whose keys are not chosen by this repository: they
 * are `sys_menu.menu_name` values as the Go project seeds them. A typo in a key
 * is invisible at runtime -- the lookup misses and the interface falls back to
 * Chinese, which is also what a menu the user created does, so nothing looks
 * wrong.
 *
 * (The dictionary pack used to be checked here too. The sys_dict_* tables are
 * gone and the two surviving option lists are constants in
 * composables/useDict.ts, translated by the ordinary language pack -- nothing
 * left to reconcile against the seed.)
 *
 * tests/unit/lang/parity.spec.ts deliberately skips this file because its
 * correct shape is asymmetric (en-US has it, zh-CN does not). This is the check
 * that covers it instead.
 *
 * A key with no row behind it is an error: it is either a typo or a menu the
 * backend dropped. A row with no key is only a notice -- that is an
 * untranslated menu, which the fallback handles, and it is the normal state
 * while a new language is being filled in.
 *
 * Needs the Go repository beside this one (or GO_ADMIN_PATH), and skips without
 * it so a UI-only checkout still builds. --require-seed turns the skip into a
 * failure, which is what CI passes.
 *
 * Run: node scripts/check-i18n-data.mjs
 */
import { readFileSync, existsSync, readdirSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const UI = join(dirname(fileURLToPath(import.meta.url)), '..')
const GO = process.env.GO_ADMIN_PATH ?? join(UI, '..', 'go-admin')
const SEED = join(GO, 'config/db.sql')

const required = process.argv.includes('--require-seed')

if (!existsSync(SEED)) {
  const where = `no seed data at ${SEED} (set GO_ADMIN_PATH to point at the Go repository)`
  if (required) {
    console.error(`cannot check the i18n data: ${where}`)
    process.exit(1)
  }
  console.log(`skipped: ${where}`)
  process.exit(0)
}

// ── The SQL side ──────────────────────────────────────────────────

/** Splits one VALUES tuple, respecting quoted strings and doubled quotes. */
const splitTuple = row => {
  const values = []
  let current = ''
  let quoted = false
  for (let i = 0; i < row.length; i++) {
    const char = row[i]
    if (quoted) {
      if (char === "'" && row[i + 1] === "'") { current += "'"; i++; continue }
      if (char === "'") { quoted = false; continue }
      current += char
      continue
    }
    if (char === "'") { quoted = true; continue }
    if (char === ',') { values.push(current.trim()); current = ''; continue }
    current += char
  }
  values.push(current.trim())
  return values
}

const sql = readFileSync(SEED, 'utf8')

/**
 * The `(?![\w])` matters: without it `sys_menu` also matches the 67
 * `sys_menu_api_rule` inserts, which have two columns and would be read as
 * menus with no name.
 */
const rowsOf = table => [
  ...sql.matchAll(new RegExp(
    String.raw`INSERT INTO [\`"]?${table}[\`"]?(?![\w])[^(]*VALUES\s*\((.*?)\);`, 'gis'
  ))
].map(match => splitTuple(match[1]))

// Column order is positional in these inserts; the indexes are the seed's own.
const MENU_ID = 0; const MENU_NAME = 1; const MENU_TITLE = 2; const MENU_TYPE = 6

// menu_type 'F' is a button: a permission point that never renders a title.
const dbMenus = rowsOf('sys_menu').filter(row => row[MENU_TYPE] !== 'F')

if (!dbMenus.length) {
  console.error('parsed no rows out of db.sql -- the insert format has changed, and this check would pass vacuously')
  process.exit(1)
}

// ── The migration side ────────────────────────────────────────────
//
// The seed is split: framework menus live in db.sql, nasub menus are planted
// by the migration chain -- which also deletes menus (the drop_* family),
// re-titles them, and even renames menu_name in place. A name that appears in
// some migration is therefore not a name that is still alive, so a grep over
// the migration sources would both over- and under-count. The Go side derives
// the final live set for us: TestMenuSeedManifest walks the whole chain and
// writes scripts/menu-seed.json (live M/C rows + the ids/names it saw die).
// When a migration touches menus and the manifest goes stale, that test
// fails and says how to regenerate it:
//
//   (in go-admin/) go test ./cmd/migrate/migration/version -run TestMenuSeedManifest -update-menu-seed
const manifestPath = join(UI, 'scripts', 'menu-seed.json')
if (!existsSync(manifestPath)) {
  console.error(`missing ${manifestPath} -- regenerate from the Go side:`)
  console.error('  go test ./cmd/migrate/migration/version -run TestMenuSeedManifest -update-menu-seed')
  process.exit(1)
}
const seed = JSON.parse(readFileSync(manifestPath, 'utf8'))
const deadIds = new Set(seed.deletedIds)
const deadNames = new Set(seed.deletedNames)

// name -> title. db.sql lands first; the chain's final state overrides it
// (same menu_id re-planted by a migration), deletions prune both sides.
const menuRows = new Map()
for (const row of dbMenus) {
  if (deadIds.has(Number(row[MENU_ID]))) continue
  menuRows.set(row[MENU_NAME], row[MENU_TITLE])
}
for (const row of seed.menus) {
  if (row.type === 'F') continue
  menuRows.set(row.name, row.title)
}
for (const name of deadNames) {
  menuRows.delete(name)
}
const menus = [...menuRows].map(([name, title]) => ({ name, title }))

// ── The language-pack side ────────────────────────────────────────

/**
 * Loads a language pack by transpiling it, not by regex.
 *
 * Regex would be lighter, but the thing this script exists to catch is a key
 * that does not match the database -- and a key written in a shape the regex
 * did not anticipate would simply not be seen, which fails in the same
 * direction as the bug. typescript is already a dependency of this repository.
 */
const load = async path => {
  const source = readFileSync(path, 'utf8')
  const { outputText } = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 }
  })
  const module = await import(`data:text/javascript;base64,${Buffer.from(outputText).toString('base64')}`)
  return module.default
}

// Every language except the default, which falls through to the database.
const LANG_DIR = join(UI, 'src/lang')
const languages = readdirSync(LANG_DIR, { withFileTypes: true })
  .filter(entry => entry.isDirectory() && existsSync(join(LANG_DIR, entry.name, 'menu.ts')))
  .map(entry => entry.name)

if (!languages.length) {
  console.error('found no language with a menu.ts -- this check would pass vacuously')
  process.exit(1)
}

let failed = false

for (const language of languages) {
  const menu = await load(join(LANG_DIR, language, 'menu.ts'))

  const report = (label, keys, entries) => {
    const known = new Set(entries.map(entry => entry.name))
    const unknown = keys.filter(key => !known.has(key))
    const untranslated = [...known].filter(key => !keys.includes(key))

    if (unknown.length) {
      failed = true
      console.error(`${language}/${label}: ${unknown.length} key(s) with no row behind them (db.sql + migrations) -- ${unknown.join(', ')}`)
    }
    if (untranslated.length) {
      console.log(`${language}/${label}: ${untranslated.length} untranslated, falls back to Chinese -- ${untranslated.join(', ')}`)
    }
    if (!unknown.length && !untranslated.length) {
      console.log(`${language}/${label}: ${keys.length} key(s), all matched`)
    }
  }

  report('menu', Object.keys(menu), menus)

  /**
   * A translation identical to the Chinese is almost always a copy-paste that
   * was never translated -- the fallback would have produced it for free.
   *
   * A notice rather than an error: a stored title can legitimately already be
   * an English word, so an entry here is not automatically wrong. See
   * 术语表.md.
   */
  const echoes = menus
    .filter(entry => menu[entry.name] === entry.title)
    .map(entry => `menu.${entry.name}`)
  if (echoes.length) {
    console.log(`${language}: ${echoes.length} translation(s) identical to the Chinese -- ${echoes.join(', ')}`)
  }
}

process.exit(failed ? 1 : 0)
