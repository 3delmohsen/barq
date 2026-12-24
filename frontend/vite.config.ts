import { defineConfig, type Plugin } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

// The dev server needs a websocket; the finished program must not talk to anything but itself.
const strict: Plugin = {
  name: 'strict-csp',
  apply: 'build',
  transformIndexHtml: (html) => html.replace(/connect-src [^"]+/, "connect-src 'self'"),
};

export default defineConfig({
  plugins: [svelte(), strict],
  server: { fs: { allow: ['..'] } }, // for the drawings in /brand
  build: { target: 'chrome120', emptyOutDir: true },
});