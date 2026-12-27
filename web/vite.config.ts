import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

const server = process.env.SAMPAI_SERVER ?? 'http://localhost:8080'

export default defineConfig({
  plugins: [vue()],
  // Data URIs would need a looser font-src.
  build: { assetsInlineLimit: 0 },
  server: { port: 5190, proxy: { '/api': server, '/v1': server, '/uji': server, '/github': server } },
})
