import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// The User Portal (ADR-0075): an application of its own, built apart from the Admin UI and served
// by the Gateway on the same origin under /portal/ (ADR-0185 also enables this in Base44 preview).
// Under the same policy as the Admin UI (ADR-0036): no inline script and no inline data beyond
// images, nothing inlined into the page.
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
