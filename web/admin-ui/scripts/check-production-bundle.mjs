// Refuses a production build that contains simulated screens (ADR-0195, "Critères de conformité").
// Usage: node scripts/check-production-bundle.mjs <dist>. Run by `npm run build`, so by the CI and
// by the image build. Every file is read: scripts, chunks, styles, page, manifest, source maps.
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join, relative } from "node:path";

// One marker per thing that can leak. scripts/production-bundle.test.ts proves that each of them is
// found in the demonstration build: a marker that no longer matches anything fails there.
export const markers = {
  "simulated identifier": /\bsim_[0-9a-z]+/,
  "simulated badge (fr)": /Données simulées/,
  "simulated badge (en)": /Simulated data/,
  "simulated text key": /\bsimulated\.(badge|sessions|takeOver|inspect|audit)\b/,
  "simulated element id": /\bsimulated-(sessions|audit|launch)-/,
  "simulated badge style": /1px[ _]dashed[ _]var\(--ob-color-status-warning\)/,
};
// Only a source map or a manifest names modules.
const modulePath = /pages\/mockup\//;

export function findMarkers(dist) {
  const files = readdirSync(dist, { recursive: true }).map((name) => join(dist, String(name))).filter((file) => statSync(file).isFile());
  if (!files.some((file) => file.endsWith(".js")) || !files.some((file) => file.endsWith(".css"))) {
    throw new Error(`${dist}: no script or no style in it, this is not a build`);
  }
  return files.flatMap((file) => {
    const text = readFileSync(file, "utf8");
    return Object.entries({ ...markers, "simulated module path": modulePath })
      .filter(([, pattern]) => pattern.test(text))
      .map(([name]) => ({ file: relative(dist, file), marker: name }));
  });
}

if (process.argv[1] === import.meta.filename) {
  const dist = process.argv[2];
  if (!dist) throw new Error("usage: check-production-bundle.mjs <dist>");
  const found = findMarkers(dist);
  for (const { file, marker } of found) console.error(`${file}: ${marker}`);
  if (found.length > 0) {
    console.error("simulated screens in a production build (ADR-0195)");
    process.exit(1);
  }
  console.log(`${dist}: no simulated screen (ADR-0195)`);
}
