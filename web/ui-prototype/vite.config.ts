import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";

// Base44 sandbox only: the prototype is served under /prototype/ so that the Admin UI dev server
// relays it on the ONE preview entry point (host port 3000), while its own port (3100) redirects
// "/" to /prototype/. Unset (every other environment), the prototype is a plain static app under "./".
const preview = process.env.BASE44_PREVIEW_MODE === "1";
// The prototype's "API réelle" tab reads the public API on demand through this same-origin relay
// (the Admin UI dev server already forwards these paths when the prototype is opened under
// /prototype/ on port 3000; the prototype's own port needs the same relay).
const gateway = process.env.BASE44_GATEWAY_URL ?? "http://api-gateway:8080";
const apiPaths = ["/auth", "/sessions", "/vault"];
// The preview proxy reaches this server as 3100-<sandbox id>.<sandbox domain>: Vite refuses an
// unknown Host, so that domain (and the public suffix) is allowed — nothing wider.
const previewHosts = [process.env.BASE44_SANDBOX_HOST_DOMAIN, process.env.BASE44_PUBLIC_HOST_SUFFIX]
  .filter((h): h is string => Boolean(h))
  .map((h) => `.${h}`);

// Direct access on the prototype's own port lands on its base path.
function rootRedirect(): Plugin {
  return {
    name: "prototype-root-redirect",
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        if (req.url === "/" || req.url === "") {
          res.statusCode = 302;
          res.setHeader("Location", "/prototype/");
          res.end();
          return;
        }
        next();
      });
    },
  };
}

export default defineConfig({
  base: preview ? "/prototype/" : "./",
  plugins: [react(), rootRedirect()],
  server: preview
    ? {
        host: "0.0.0.0",
        port: 3100,
        strictPort: true,
        allowedHosts: previewHosts,
        proxy: Object.fromEntries(apiPaths.map((path) => [path, { target: gateway }])),
        watch: {
          usePolling: true,
        },
      }
    : { port: 3100, watch: { usePolling: true } },
  build: {
    outDir: "dist",
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
    sourcemap: false,
  },
});
