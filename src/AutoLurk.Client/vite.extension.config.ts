import { svelte } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vite';

export default defineConfig({
  root: 'extension',
  base: './',
  plugins: [svelte()],
  build: {
    outDir: '../dist-extension',
    emptyOutDir: true,
    // Mozilla reviews the built code.
    minify: false,
    modulePreload: false,
    rolldownOptions: { input: ['extension/popup.html', 'extension/options.html'] },
  },
});
