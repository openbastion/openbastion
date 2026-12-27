import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

const root = fileURLToPath(new URL(".", import.meta.url));

export default defineConfig({
  root,
  cacheDir: "/tmp/openbastion-ui-lab-vite-cache",
  base: "/prototype/",
  plugins: [react()],
  resolve: { dedupe: ["react", "react-dom"], preserveSymlinks: true },
  server: { host: "0.0.0.0", port: 3100, strictPort: true },
  build: {
    outDir: resolve(root, "dist"),
    emptyOutDir: true,
    assetsInlineLimit: 0,
    rollupOptions: {
      input: {
        hub: resolve(root, "index.html"),
        admin: resolve(root, "apps/admin-ui/index.html"),
        portal: resolve(root, "apps/user-portal/index.html"),
        legacy: resolve(root, "legacy.html"),
      },
    },
  },
});
