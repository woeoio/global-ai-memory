import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// dev 调试：GAM_API / GAM_TOKEN 环境变量可指向真实服务，缺省走本机
// 用法：GAM_API=http://192.168.23.51:8900 GAM_TOKEN=xxx pnpm dev
const API = process.env.GAM_API || 'http://127.0.0.1:8900'
const TOKEN = process.env.GAM_TOKEN || ''

const apiProxy = {
  target: API,
  changeOrigin: true,
  ...(TOKEN ? { headers: { Authorization: `Bearer ${TOKEN}` } } : {})
}

export default defineConfig({
  base: '/dashboard/',
  plugins: [vue()],
  build: {
    outDir: 'dist',
    chunkSizeWarningLimit: 1500
  },
  server: {
    proxy: {
      '/dashboard/api': apiProxy,
      '/api': apiProxy
    }
  }
})
