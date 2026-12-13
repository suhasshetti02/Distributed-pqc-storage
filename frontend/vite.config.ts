import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

const target = process.env.VITE_API_TARGET || 'http://127.0.0.1:8088'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/v1': {
        target,
        changeOrigin: true,
      },
      '/metrics': {
        target,
        changeOrigin: true,
      },
      '/healthz': {
        target,
        changeOrigin: true,
      },
      '/readyz': {
        target,
        changeOrigin: true,
      },
    },
  },
})
