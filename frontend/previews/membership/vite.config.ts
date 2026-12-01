import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { resolve } from 'node:path'

// Local UI review only: real membership components, neutral layout, fixture API, no network writes.
export default defineConfig({
  plugins: [{ name: 'preview-layout', enforce: 'pre', load(id) {
    if (id.endsWith('/components/layout/AppLayout.vue')) return '<template><main class="px-4 py-8 sm:px-8"><slot /></main></template>'
  } }, vue()],
  resolve: { alias: { '@': resolve(__dirname, '../../src') } },
  server: { host: '127.0.0.1', port: 5197, strictPort: true },
})
