/**
 * Checks that the back end's stable business error codes and the front end's
 * English lines for them are the same set.
 *
 * The codes live in two hand-maintained tables: the registry in go-admin
 * (app/nasub/service/errcode.go) sends X-Nasub-Error-Code, and codeEn in
 * src/utils/errorI18n.ts translates by that code. Neither side can see the
 * other, so a code added to one and not the other showed up as an untranslated
 * message in the en-US UI and nowhere else. Both directions are checked:
 *   1. a registered code with no English line — en-US users see the Chinese
 *   2. an English line for a code that no longer exists — dead weight that
 *      reads as coverage
 *
 * Needs the Go repository beside this one (or GO_ADMIN_PATH). Skips with a
 * notice when it is absent, so a UI-only checkout still installs and builds;
 * --require-registry turns the skip into a failure, which is what CI passes.
 *
 * Run: node scripts/check-error-codes.mjs
 */
import { readFileSync, existsSync } from 'node:fs'
import { join, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

const UI = join(dirname(fileURLToPath(import.meta.url)), '..')
const GO = process.env.GO_ADMIN_PATH ?? join(UI, '..', 'go-admin')

const REGISTRY = join(GO, 'app', 'nasub', 'service', 'errcode.go')
const MAPPING = join(UI, 'src', 'utils', 'errorI18n.ts')

const required = process.argv.includes('--require-registry')

if (!existsSync(REGISTRY)) {
  const where = `no error-code registry at ${REGISTRY} (set GO_ADMIN_PATH to point at a go-admin checkout)`
  if (required) {
    console.error(`cannot check the error codes: ${where}`)
    process.exit(1)
  }
  console.log(`skipped: ${where}`)
  process.exit(0)
}

// ── Reading both sides ────────────────────────────────────────────

/** The registry's keys: `"code": "Chinese message"` lines, one entry each. */
const registry = readFileSync(REGISTRY, 'utf8')
const backend = [...registry.matchAll(/^\s*"([a-z0-9_.]+)":\s*"/gm)].map(m => m[1])

/**
 * The keys of codeEn, and only that table: the file holds a second table keyed
 * by Chinese text (zhToEn), which would otherwise read as so many unknown codes.
 */
const mapping = readFileSync(MAPPING, 'utf8')
const start = mapping.indexOf('const codeEn')
if (start === -1) {
  console.error(`cannot find the codeEn table in ${MAPPING}`)
  process.exit(1)
}
const end = mapping.indexOf('\n}', start)
const frontend = [...mapping.slice(start, end).matchAll(/'([a-z0-9_.]+)':/g)].map(m => m[1])

if (backend.length === 0 || frontend.length === 0) {
  console.error(`read nothing usable: ${backend.length} backend codes, ${frontend.length} frontend codes — the parsing no longer matches the files`)
  process.exit(1)
}

// ── Comparing ─────────────────────────────────────────────────────

const duplicates = list => [...new Set(list.filter((code, i) => list.indexOf(code) !== i))]
const missing = backend.filter(code => !frontend.includes(code))
const stale = frontend.filter(code => !backend.includes(code))

for (const code of duplicates(frontend)) {
  console.error(`codeEn lists ${code} more than once — the last line wins, the others are dead`)
}
for (const code of missing) {
  console.error(`registered but not translated: ${code} has no line in codeEn (src/utils/errorI18n.ts)`)
}
for (const code of stale) {
  console.error(`translated but not registered: ${code} is in codeEn but not in errcode.go — drop it`)
}

if (missing.length || stale.length || duplicates(frontend).length) {
  console.error(`error codes out of step: ${backend.length} registered, ${frontend.length} translated`)
  process.exit(1)
}
console.log(`error codes in step: ${backend.length} registered, all translated`)
