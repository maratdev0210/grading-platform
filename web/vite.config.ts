import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    proxy: {
      '/api/tasks': 'http://127.0.0.1:8081',
      '/api/session': 'http://127.0.0.1:8082',
      '/api/submissions': 'http://127.0.0.1:8082',
    },
  },
})
