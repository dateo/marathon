import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath } from "node:url";

// Built into ../web, which the broker embeds and serves.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  build: {
    outDir: "../web", emptyOutDir: true, assetsDir: "assets",
    // The terminal is a page of its own: it alone may use inline styles (xterm.js).
    rollupOptions: { input: { main: fileURLToPath(new URL("./index.html", import.meta.url)), terminal: fileURLToPath(new URL("./terminal.html", import.meta.url)), view: fileURLToPath(new URL("./view.html", import.meta.url)) } },
  },
  server: { proxy: { "/api": "http://127.0.0.1:8791" } },
  test: { environment: "jsdom", include: ["src/**/*.test.{js,jsx}"] },
});
