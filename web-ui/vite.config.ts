import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

// The Go server listens on :8080 (see `make dev`). Only the dev server proxies, and not with the mock API: a real farm
// may run on that port, and what the mock does not catch (an image, a link) must not reach it.
const api = 'http://127.0.0.1:8080'

export default defineConfig(({ mode }) => ({
  plugins: [react()],
  build: { outDir: 'dist', sourcemap: false, chunkSizeWarningLimit: 700 },
  server: {
    port: 5173,
    proxy: mode === 'mock' ? undefined : { '/api': api, '/healthz': api, '/install.sh': api, '/install.ps1': api, '/dl': api },
    // golden JSON fixtures live in ../backend (see src/api/types.test.ts)
    fs: { allow: ['..'] },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/test-setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    css: false,
    // whole pages in jsdom are slow when the machine is busy
    testTimeout: 20_000,
  },
}))
