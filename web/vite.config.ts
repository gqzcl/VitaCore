import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

declare const process: { env: Record<string, string | undefined> };

const backendTarget = process.env.VITACORE_BACKEND_URL || 'http://127.0.0.1:8080';

export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/healthz': {
        target: backendTarget,
        changeOrigin: false,
      },
      '/mcp': {
        target: backendTarget,
        changeOrigin: false,
      },
    },
  },
  preview: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/healthz': {
        target: backendTarget,
        changeOrigin: false,
      },
      '/mcp': {
        target: backendTarget,
        changeOrigin: false,
      },
    },
  },
  test: {
    environment: 'node',
    globals: true,
  },
});
