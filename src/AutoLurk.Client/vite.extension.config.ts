import { cpSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { defineConfig, type Plugin } from 'vite';

const OUT = 'dist-extension';

/** Each browser warns about the background entry of the other one. */
const perBrowser: Plugin = {
  name: 'per-browser',
  closeBundle() {
    cpSync(`${OUT}/chromium`, `${OUT}/firefox`, { recursive: true });
    for (const [browser, unused] of [
      ['chromium', 'scripts'],
      ['firefox', 'service_worker'],
    ]) {
      const path = `${OUT}/${browser}/manifest.json`;
      const manifest = JSON.parse(readFileSync(path, 'utf8'));
      delete manifest.background[unused!];
      writeFileSync(path, `${JSON.stringify(manifest, null, 2)}\n`);
    }
  },
};

rmSync(OUT, { recursive: true, force: true });

export default defineConfig({
  root: 'extension',
  base: './',
  plugins: [svelte(), perBrowser],
  build: {
    outDir: `../${OUT}/chromium`,
    emptyOutDir: true,
    // Mozilla reviews the built code.
    minify: false,
    modulePreload: false,
    rolldownOptions: { input: ['extension/popup.html', 'extension/options.html'] },
  },
});
