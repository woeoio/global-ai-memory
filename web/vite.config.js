import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  base: '/dashboard/',
  plugins: [vue()],
  build: {
    outDir: 'dist',
    chunkSizeWarningLimit: 1500
  },
  server: {
    proxy: {
      '/dashboard/api': 'http://127.0.0.1:8900',
      '/api': 'http://127.0.0.1:8900'
    }
  }
})
