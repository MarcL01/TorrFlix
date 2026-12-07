import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { readdirSync, readFileSync, statSync, unlinkSync, writeFileSync } from 'node:fs'
import { extname, join } from 'node:path'
import { constants, gzipSync } from 'node:zlib'
import { defineConfig, type Plugin } from 'vite'

// The Go server (default :8080) serves the API, streams and the embedded build.
// In dev, Vite proxies every backend route to it.
const backend = process.env.TORRFLIX_DEV_BACKEND ?? 'http://127.0.0.1:8080'

/**
 * Replaces each text asset in the build with its gzip (`index-abc.js` becomes
 * `index-abc.js.gz`), so the binary embeds the UI compressed and the server
 * sends those bytes as they are. Gzip, not Brotli: browsers only ask for
 * Brotli over HTTPS, and TorrFlix is mostly reached over plain http on a LAN.
 * index.html stays as it is (tiny, and served for every client route).
 */
function gzipAssets(): Plugin {
  const text = new Set(['.js', '.mjs', '.css', '.html', '.svg', '.json', '.txt', '.map', '.webmanifest', '.xml'])
  let outDir = 'dist'
  return {
    name: 'torrflix-gzip-assets',
    apply: 'build',
    configResolved(c) {
      outDir = c.build.outDir
    },
    closeBundle() {
      const walk = (dir: string): string[] =>
        readdirSync(dir, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? walk(join(dir, e.name)) : [join(dir, e.name)]))
      let before = 0
      let after = 0
      for (const file of walk(outDir)) {
        if (!text.has(extname(file)) || file.endsWith('index.html') || statSync(file).size < 1024) continue
        const raw = readFileSync(file)
        const gz = gzipSync(raw, { level: constants.Z_BEST_COMPRESSION })
        if (gz.length > raw.length * 0.9) continue // not worth it
        writeFileSync(file + '.gz', gz)
        unlinkSync(file)
        before += raw.length
        after += gz.length
      }
      if (before) console.log(`gzipped assets: ${(before / 1e6).toFixed(2)} MB -> ${(after / 1e6).toFixed(2)} MB`)
    },
  }
}

export default defineConfig({
  plugins: [react(), tailwindcss(), gzipAssets()],
  resolve: { alias: { '@': new URL('./src', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1') } },
  server: {
    port: 5173,
    // Anchored regex: a bare '/s' prefix would also swallow /src/* module requests.
    proxy: { '^/(api|stream|s|m3u|sub)/': { target: backend, changeOrigin: false } },
  },
  build: { outDir: 'dist', emptyOutDir: true, chunkSizeWarningLimit: 1200 },
})
