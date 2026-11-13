import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath, URL } from 'node:url'

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const backendTarget = env.VITE_BACKEND_URL || 'http://localhost:8091'

  return {
    base: '/',
    plugins: [vue(), tailwindcss()],
    resolve: {
      alias: {
        '@': fileURLToPath(new URL('./src', import.meta.url)),
      },
    },
    server: {
      port: 3000,
      proxy: {
        // WebSocket — PHẢI đặt TRƯỚC '/api' để match trước.
        // ws: true cho phép Vite proxy WebSocket upgrade request.
        '/api/ws': {
          target: backendTarget,
          changeOrigin: true,
          ws: true,
        },
        // Các API proxy khác
        '/api': { target: backendTarget, changeOrigin: true },
        '/login': { target: backendTarget, changeOrigin: true },
        '/logout': { target: backendTarget, changeOrigin: true },
        '/setup': { target: backendTarget, changeOrigin: true },
        '/reset-admin': { target: backendTarget, changeOrigin: true },
        '/download': { target: backendTarget, changeOrigin: true },
        '/static': { target: backendTarget, changeOrigin: true },
        '/webdav': { target: backendTarget, changeOrigin: true },
        '/s3': { target: backendTarget, changeOrigin: true },
        // Dùng regex để '/s' không nuốt mất '/src/*' của Vite.
        '^/s/': { target: backendTarget, changeOrigin: true },
        '^/dl/': { target: backendTarget, changeOrigin: true },
      },
    },
    build: {
      outDir: 'dist',
      sourcemap: false,
    },
  }
})
