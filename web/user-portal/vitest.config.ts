import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import viteConfig from "./vite.config";

// The User Portal's test runner, kept apart from vite.config.ts as in the Admin UI. The build-time
// constants are taken from vite.config.ts itself: a test that imports the legal notice would
// otherwise fail on an undefined global, and two definitions would drift.
export default defineConfig({
  define: viteConfig.define,
  plugins: [react()],
  resolve: { dedupe: ["react", "react-dom"], preserveSymlinks: true },
  test: {
    environment: "jsdom",
    globals: true,
    setupFiles: ["./src/test-setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    // A test walks a whole journey (login, navigation, page): on a loaded runner it can take
    // seconds. Above the async queries' 5 s (test-setup.ts), so that what times out is the query
    // that waited, with its message — not the test around it.
    testTimeout: 20_000,
  },
});
