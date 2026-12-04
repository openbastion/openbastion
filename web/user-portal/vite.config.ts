import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The User Portal (ADR-0075): an application of its own, built apart from the Admin UI, meant to be
// served by the Gateway on the same origin under /portal/ — a path not served yet (ADR-0075 § 7):
// it is defined and tested before the portal is exposed. Under the same policy as the Admin UI
// (ADR-0036): no inline script and no inline data beyond images, nothing inlined into the page.
export default defineConfig({
  base: "/portal/",
  plugins: [react()],
  resolve: { dedupe: ["react", "react-dom"], preserveSymlinks: true },
  build: {
    outDir: "dist",
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
    sourcemap: false,
  },
});
