import { defineConfig } from "vite";

export default defineConfig({
  server: {
    proxy: {
      // Labs checks the browser-facing authority on both reads and writes.
      "/api": { target: "http://127.0.0.1:8080", changeOrigin: false },
    },
  },
});
