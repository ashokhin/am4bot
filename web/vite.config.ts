import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vite'

const dirname = path.dirname(fileURLToPath(import.meta.url))

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      '@': path.resolve(dirname, './src'),
    },
  },
  build: {
    rolldownOptions: {
      output: {
        // Third-party code changes far less often than the app itself, so
        // keeping it in its own chunks lets browsers reuse their cached
        // copy across app releases.
        codeSplitting: {
          groups: [
            { name: 'react', test: /node_modules[\\/](react|react-dom|react-router|react-router-dom|scheduler)[\\/]/ },
            { name: 'ui-vendor', test: /node_modules[\\/](@radix-ui|@floating-ui|lucide-react|sonner|i18next|react-i18next)/ },
          ],
        },
      },
    },
  },
  server: {
    proxy: {
      // dev-only convenience: forwards to apiserver so the browser sees
      // same-origin requests (simplest, cookie-safe way to talk to the
      // API without CORS config) instead of hardcoding a backend URL.
      // Production instead has a reverse proxy route /api and
      // /internal appropriately in front of the built static files.
      '/api': {
        target: process.env.VITE_API_PROXY_TARGET ?? 'http://localhost:8080',
        changeOrigin: true,
      },
    },
  },
})
