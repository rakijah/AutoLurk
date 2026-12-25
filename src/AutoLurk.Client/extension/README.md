# AutoLurk browser extension

To build it into `dist-extension/chromium` and `dist-extension/firefox`, run this in the folder with `package.json`, with Node.js 24 or newer:

```sh
npm ci
npm run build:extension
```

`public` is copied unchanged. The popup and the settings page are built from the Svelte files here and in `src`.
