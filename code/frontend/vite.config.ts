import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

// In development the API is proxied, so the app and the API share one
// origin: no CORS, and the OAuth login cookie and callback stay same-site.
// Production serves the built app and /api from one origin the same way.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      "/api": { target: process.env.API_URL ?? "http://localhost:8080", changeOrigin: false },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    restoreMocks: true,
    unstubGlobals: true,
  },
});
