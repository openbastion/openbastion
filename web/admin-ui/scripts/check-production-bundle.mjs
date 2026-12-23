// Refuses a build that contains simulated data (ADR-0195). Usage:
//   node scripts/check-production-bundle.mjs <dist>
// Run by `npm run build`, so by the CI and by the image build. Every file is read.
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join, relative } from "node:path";

// What the simulated screens removed on 23 December 2026 were made of.
const markers = {
  "simulated identifier": /\bsim_[0-9a-z]+/,
  "simulated badge (fr)": /Données simulées/,
  "simulated badge (en)": /Simulated data/,
  "simulated text key": /\bsimulated\.(badge|sessions|takeOver|inspect|audit)\b/,
  "simulated element id": /\bsimulated-(sessions|audit|launch)-/,
  "simulated module path": /pages\/mockup\//,
};

export function findMarkers(dist) {
  const files = readdirSync(dist, { recursive: true }).map((name) => join(dist, String(name))).filter((file) => statSync(file).isFile());
  if (!files.some((file) => file.endsWith(".js"))) throw new Error(`${dist}: no script in it, this is not a build`);
  return files.flatMap((file) => {
    const text = readFileSync(file, "utf8");
    return Object.entries(markers).filter(([, pattern]) => pattern.test(text)).map(([marker]) => ({ file: relative(dist, file), marker }));
  });
}

if (process.argv[1] === import.meta.filename) {
  const dist = process.argv[2];
  if (!dist) throw new Error("usage: check-production-bundle.mjs <dist>");
  const found = findMarkers(dist);
  for (const { file, marker } of found) console.error(`${file}: ${marker}`);
  if (found.length > 0) {
    console.error("simulated data in a production build (ADR-0195)");
    process.exit(1);
  }
  console.log(`${dist}: no simulated data (ADR-0195)`);
}
