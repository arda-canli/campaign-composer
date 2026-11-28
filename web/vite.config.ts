import { fileURLToPath, URL } from 'node:url'
import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vitest/config'

// The dev server proxies /v1 to a locally running api so the browser sees one
// origin, as it does behind nginx: the session cookie is SameSite=Strict and
// the api refuses cross-site writes. changeOrigin stays off so the Host header
// still matches the browser's Origin.
export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  server: {
    port: 5173,
    proxy: {
      '/v1': { target: 'http://localhost:8080', changeOrigin: false },
    },
  },
  build: {
    sourcemap: false,
    // The landing's three.js chunk (FE8) is lazy and large on purpose.
    chunkSizeWarningLimit: 700,
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.ts'],
    // Every test starts in English (the suite predates the Turkish default); see src/test/setup.ts.
    setupFiles: ['src/test/setup.ts'],
    // Every test stubs fetch/EventSource itself; nothing may reach a network.
    restoreMocks: true,
    unstubGlobals: true,
  },
})
