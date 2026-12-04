import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

// The User Portal's test runner, kept apart from vite.config.ts as in the Admin UI.
export default defineConfig({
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
