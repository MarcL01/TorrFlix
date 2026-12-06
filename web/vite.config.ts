import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// The Go server (default :8080) serves the API, streams and the embedded build.
// In dev, Vite proxies every backend route to it.
const backend = process.env.TORRFLIX_DEV_BACKEND ?? 'http://127.0.0.1:8080'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': new URL('./src', import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, '$1') } },
  server: {
    port: 5173,
    // Anchored regex: a bare '/s' prefix would also swallow /src/* module requests.
    proxy: { '^/(api|stream|s|m3u|sub)/': { target: backend, changeOrigin: false } },
  },
  build: { outDir: 'dist', emptyOutDir: true, chunkSizeWarningLimit: 1200 },
})
