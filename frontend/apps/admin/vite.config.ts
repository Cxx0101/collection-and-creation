import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const apiProxyTarget = process.env.VITE_API_PROXY_TARGET || 'http://127.0.0.1:8090'
const apiProxyOrigin = new URL(apiProxyTarget).origin

export default defineConfig({
  base: '/admin/',
  plugins: [react()],
  server: {
    port: 5184,
    strictPort: true,
    proxy: {
      '/api': { target: apiProxyTarget, changeOrigin: true, headers: { Origin: apiProxyOrigin } },
      '/uploads': { target: apiProxyTarget, changeOrigin: true, headers: { Origin: apiProxyOrigin } },
    },
  },
})
