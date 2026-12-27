import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [react()],
  build: { assetsInlineLimit: 0 },
  server: { proxy: { '/api': { target: 'http://localhost:4747', configure: p => p.on('proxyReq', r => r.removeHeader('origin')) } } },
})
