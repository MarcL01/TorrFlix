// Orval post-processing: generated hooks trip `noUnusedLocals` on helper types, so mark
// generated files `@ts-nocheck` (the types they export are still consumed normally).
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const root = new URL('./gen', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1')

function walk(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) walk(p)
    else if (p.endsWith('.ts')) {
      const src = readFileSync(p, 'utf8')
      if (!src.startsWith('// @ts-nocheck')) writeFileSync(p, '// @ts-nocheck\n' + src)
    }
  }
}
walk(root)
