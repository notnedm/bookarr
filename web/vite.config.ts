import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
  // Relative asset URLs resolve against <base href>, which the backend rewrites for URL bases.
  base: './',
  plugins: [react(), tailwindcss()],
  build: {
    outDir: '../internal/webui/static/dist',
    emptyOutDir: true,
  },
  server: {
    proxy: { '/api': 'http://localhost:8789' },
  },
})
