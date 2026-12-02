import { defineConfig } from 'vite';

export default defineConfig({
  build: {
    // The Go server embeds this folder (see embed.go).
    outDir: 'static/dist',
    emptyOutDir: true,
    // Phaser alone is over a megabyte.
    chunkSizeWarningLimit: 1600,
  },
  server: {
    // `npm run dev` serves the client with hot reload and forwards /ws to
    // the Go server on 18080. No changeOrigin: the server's same-origin
    // check compares the page's Origin with the Host it receives.
    proxy: { '/ws': { target: 'ws://127.0.0.1:18080', ws: true } },
  },
  test: {
    include: ['test/unit/**/*.test.js'],
    environment: 'node',
  },
});
