import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    // Keine Inline-Skripte und keine externen Ressourcen, damit die CSP
    // "default-src 'self'" des Servers ohne Ausnahmen greift.
    assetsInlineLimit: 0,
    sourcemap: false,
  },
  server: {
    // Entwicklungsserver nur lokal.
    host: "127.0.0.1",
  },
  test: {
    environment: "jsdom",
  },
});
