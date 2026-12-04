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
  },
});
