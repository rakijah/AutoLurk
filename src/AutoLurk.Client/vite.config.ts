import { svelte } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vite';

export default defineConfig({
  plugins: [svelte()],
  build: {
    outDir: '../AutoLurk.Web/wwwroot',
    emptyOutDir: true,
  },
  server: {
    proxy: { '/api': { target: 'http://localhost:5080', changeOrigin: false } },
  },
});
