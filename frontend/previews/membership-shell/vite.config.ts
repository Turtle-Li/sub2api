import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { resolve } from 'node:path'

// Local UI review of the member shell (header, sidebar, dashboard). The shell identity comes from a
// fixture (?level=0..6 or none) instead of the real store; every API call resolves to empty data, no network.
export default defineConfig({
  plugins: [vue()],
  resolve: { alias: [
    { find: '@/composables/useShellMembership', replacement: resolve(__dirname, 'identity.ts') },
    { find: '@', replacement: resolve(__dirname, '../../src') },
  ] },
  server: { host: '127.0.0.1', port: 5198, strictPort: true },
})
