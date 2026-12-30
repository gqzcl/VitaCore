import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

declare const process: { env: Record<string, string | undefined> }

const backendTarget = process.env.VITACORE_BACKEND_URL || 'http://127.0.0.1:8080'
const proxy = {
  '/vault': { target: backendTarget, changeOrigin: false },
  '/healthz': {
    target: backendTarget,
    changeOrigin: false,
  },
  '/mcp': {
    target: backendTarget,
    changeOrigin: false,
  },
  '/admin/api': {
    target: backendTarget,
    changeOrigin: false,
  },
}

export default defineConfig({
  base: './',
  plugins: [react()],
  build: {
    // The gateway permits same-origin fonts only, including the smaller language subsets.
    assetsInlineLimit: 0,
    rollupOptions: { output: { manualChunks: { react: ['react', 'react-dom/client'] } } },
  },
  server: {
    // React Fast Refresh injects an inline script that the admin CSP blocks.
    hmr: false,
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy,
  },
  preview: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy,
  },
  test: {
    environment: 'node',
    globals: true,
  },
})
