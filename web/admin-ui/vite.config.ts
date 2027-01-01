import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Base44 sandbox only (docker-compose.base44.yml sets BASE44_PREVIEW_MODE=1): the dev server is
// the entry point on its own port instead of the Gateway's /ui/, so it answers at the root and
// forwards the public API paths to the Gateway — the UI keeps ONE origin, as in production.
// Unset (every other environment, including `vite build`), nothing below applies.
const preview = process.env.BASE44_PREVIEW_MODE === "1";
const gateway = process.env.BASE44_GATEWAY_URL ?? "http://api-gateway:8080";
// `/me` is the User Portal's own read surface (ADR-0196): the portal is relayed below, so its API
// has to reach the Gateway through here too.
const apiPaths = ["/auth", "/sessions", "/vault", "/policies", "/reports", "/healthz", "/me", "/directory", "/audit"];
// The User Portal is served by the Gateway under /portal/ (ADR-0185), on its own port in the
// sandbox — which the preview does not expose. Relaying it here keeps ONE entry point, as in
// production, and makes the portal visible and verifiable in the preview.
const portalPath = "/portal";
// The interactive mock-up (web/ui-prototype, ADR-0195: never shipped in production) also runs on
// its own sandbox port (3100). Relaying it here lets the owner validate the flows from the single
// preview entry point; its own port still serves it directly.
const prototypePath = "/prototype";
const prototypeUrl = process.env.BASE44_PROTOTYPE_URL ?? "http://ui-prototype:3100";
// The preview proxy reaches this server as 3000-<sandbox id>.<sandbox domain>: Vite refuses an
// unknown Host, so that domain (and the public suffix) is allowed — nothing wider.
const previewHosts = [process.env.BASE44_SANDBOX_HOST_DOMAIN, process.env.BASE44_PUBLIC_HOST_SUFFIX]
  .filter((h): h is string => Boolean(h))
  .map((h) => `.${h}`);

// Served by the Gateway under /ui/ (ADR-0036), under a policy that allows no inline script and
// no inline data beyond images: nothing is inlined into the page.
export default defineConfig({
  base: preview ? "/" : "/ui/",
  // The favicon and the touch icon (ADR-0216): copied as they are to the root of dist/ from the
  // brand files of the design-tokens package, the single source shared with the other application.
  // No web manifest: the Gateway's policy has no manifest-src, and is not relaxed for one.
  publicDir: "../packages/design-tokens/brand/app-icons",
  define: {
    __OPENBASTION_SOURCE_REPOSITORY__: JSON.stringify(
      process.env.OPENBASTION_SOURCE_REPOSITORY ?? "https://github.com/openbastion/openbastion",
    ),
    __OPENBASTION_SOURCE_REVISION__: JSON.stringify(
      process.env.OPENBASTION_SOURCE_REVISION ?? process.env.GITHUB_SHA ?? "unknown",
    ),
  },
  plugins: [react()],
  resolve: { dedupe: ["react", "react-dom"], preserveSymlinks: true },
  server: preview
    ? {
        host: "0.0.0.0",
        port: 3000,
        allowedHosts: previewHosts,
        proxy: {
          ...Object.fromEntries(apiPaths.map((p) => [p, {
            target: gateway,
            ws: p === "/sessions",
            // ADR-0137: a screen is addressable at the root here (/sessions is also an API path). A
            // browser navigation (document request) gets the app; fetch/XHR calls still reach the Gateway.
            bypass: (req: { headers: Record<string, string | string[] | undefined> }) =>
              req.headers["sec-fetch-dest"] === "document" || (req.headers.accept ?? "").toString().startsWith("text/html")
                ? "/index.html"
                : undefined,
          }])),
          // Every /portal request goes to the Gateway: its HTML, its assets and its API, exactly as
          // the Gateway serves them, so the portal keeps the origin it has in production.
          [portalPath]: { target: gateway },
          // The mock-up is served under /prototype/ (its Vite base), with no API at all.
          [prototypePath]: { target: prototypeUrl },
        },
      }
    : undefined,
  build: {
    outDir: "dist",
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
    sourcemap: false,
  },
  // The tests have their own configuration: vitest.config.ts.
});
