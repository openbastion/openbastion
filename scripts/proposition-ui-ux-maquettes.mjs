// SPDX-License-Identifier: AGPL-3.0-only
// Builds the SVG mockups of docs/ui/proposition-ui-ux/images/ from their HTML sources
// (docs/ui/proposition-ui-ux/sources/). Each page is laid out by Chromium with the product's own
// tokens and fonts (web/packages/design-tokens), then written out as vector SVG: boxes become
// rect/path, text nodes become <text> one line at a time, inline icons are copied with their
// colours resolved. scripts/proposition-ui-ux-polices.py then embeds the subsets of Inter and IBM
// Plex Mono the page uses, so the file renders the same everywhere, with no external resource.
//
// Usage, from the repository root (Playwright comes from the Admin UI's dependencies):
//   node scripts/proposition-ui-ux-maquettes.mjs            # every source
//   node scripts/proposition-ui-ux-maquettes.mjs 05 06      # sources whose name starts with these
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { extname, join, normalize, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(fileURLToPath(new URL("..", import.meta.url)));
const require = createRequire(join(root, "web/admin-ui/package.json"));
const { chromium } = require("@playwright/test");

const sourcesDir = join(root, "docs/ui/proposition-ui-ux/sources");
const imagesDir = join(root, "docs/ui/proposition-ui-ux/images");
const width = 1440;
const height = 1052;

// A static server on the repository: the sources load the tokens, the fonts and the icons from
// the packages, as the applications do, and fetch() works (it does not on file://).
const types = { ".html": "text/html", ".css": "text/css", ".js": "text/javascript", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".json": "application/json" };
const server = createServer((req, res) => {
  const path = normalize(decodeURIComponent(new URL(req.url, "http://x").pathname)).replace(/^(\.\.[/\\])+/, "");
  const file = join(root, path);
  if (!file.startsWith(root)) { res.writeHead(403).end(); return; }
  try {
    const body = readFileSync(file);
    res.writeHead(200, { "Content-Type": types[extname(file)] ?? "application/octet-stream" }).end(body);
  } catch {
    res.writeHead(404).end();
  }
});
await new Promise((ok) => server.listen(0, "127.0.0.1", ok));
const base = `http://127.0.0.1:${server.address().port}`;

const filters = process.argv.slice(2);
const sources = readdirSync(sourcesDir).filter((f) => /^\d\d-.*\.html$/.test(f) && (filters.length === 0 || filters.some((p) => f.startsWith(p))));
const work = mkdtempSync(join(tmpdir(), "maquettes-"));
// CHROMIUM_PATH: a Chromium other than the one this Playwright version downloads (a sandbox image).
const browser = await chromium.launch(process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {});
try {
  for (const name of sources) {
    const page = await browser.newPage({ viewport: { width, height }, deviceScaleFactor: 1 });
    const problems = [];
    page.on("pageerror", (e) => problems.push(String(e)));
    page.on("requestfailed", (r) => problems.push(`requête échouée : ${r.url()}`));
    page.on("response", (r) => { if (r.status() >= 400) problems.push(`${r.status()} ${r.url()}`); });
    await page.goto(`${base}/docs/ui/proposition-ui-ux/sources/${name}`);
    await page.waitForFunction(() => document.body.dataset.ready === "1");
    await page.evaluate(() => document.fonts.ready);
    const result = await page.evaluate(toSVG, { width, height });
    if (problems.length) throw new Error(`${name} : ${problems.join(" ; ")}`);
    const out = join(imagesDir, name.replace(/\.html$/, ".svg"));
    const raw = join(work, name + ".json");
    writeFileSync(raw, JSON.stringify(result));
    execFileSync("python3", ["-I", join(root, "scripts/proposition-ui-ux-polices.py"), raw, join(root, "web/packages/design-tokens/fonts"), out], { stdio: "inherit" });
    for (const w of result.warnings) console.warn(`${name} : ${w}`);
    console.log(`${out.slice(root.length + 1)}`);
    await page.close();
  }
} finally {
  await browser.close();
  server.close();
}

// ---------------------------------------------------------------------------------------------
// Runs in the page: the laid-out DOM as SVG markup, the characters each font draws, warnings.
function toSVG({ width, height }) {
  const out = [];
  const defs = [];
  const fonts = {};
  const warnings = [];
  let ids = 0;
  const num = (v) => Math.round(v * 100) / 100;
  const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

  function colour(c) {
    const m = /rgba?\(([^)]+)\)/.exec(c || "");
    if (!m) return null;
    const p = m[1].split(/[ ,/]+/).filter(Boolean).map(Number);
    const a = p.length > 3 ? p[3] : 1;
    if (a === 0) return null;
    const hex = "#" + p.slice(0, 3).map((v) => Math.round(v).toString(16).padStart(2, "0")).join("").toUpperCase();
    return { hex, a: num(a) };
  }
  const paint = (c, attr = "fill") => (c.a < 1 ? `${attr}="${c.hex}" ${attr}-opacity="${c.a}"` : `${attr}="${c.hex}"`);

  function radii(cs, w, h) {
    const r = ["borderTopLeftRadius", "borderTopRightRadius", "borderBottomRightRadius", "borderBottomLeftRadius"].map((k) => parseFloat(cs[k]) || 0);
    const k = Math.min(1, ...[w / (r[0] + r[1] || 1), w / (r[2] + r[3] || 1), h / (r[0] + r[3] || 1), h / (r[1] + r[2] || 1)]);
    return r.map((v) => v * k);
  }
  function shape(x, y, w, h, r, attrs) {
    if (w <= 0 || h <= 0) return "";
    if (r.every((v) => v === r[0])) {
      return `<rect x="${num(x)}" y="${num(y)}" width="${num(w)}" height="${num(h)}"${r[0] ? ` rx="${num(r[0])}"` : ""} ${attrs}/>`;
    }
    const [tl, tr, br, bl] = r;
    const d = `M${num(x + tl)} ${num(y)}H${num(x + w - tr)}${tr ? `A${num(tr)} ${num(tr)} 0 0 1 ${num(x + w)} ${num(y + tr)}` : ""}V${num(y + h - br)}${br ? `A${num(br)} ${num(br)} 0 0 1 ${num(x + w - br)} ${num(y + h)}` : ""}H${num(x + bl)}${bl ? `A${num(bl)} ${num(bl)} 0 0 1 ${num(x)} ${num(y + h - bl)}` : ""}V${num(y + tl)}${tl ? `A${num(tl)} ${num(tl)} 0 0 1 ${num(x + tl)} ${num(y)}` : ""}Z`;
    return `<path d="${d}" ${attrs}/>`;
  }

  function shadowFilter(cs) {
    if (!cs.boxShadow || cs.boxShadow === "none") return "";
    // The first shadow only: "rgba(...) x y blur spread".
    const m = /(rgba?\([^)]+\))\s+(-?[\d.]+)px\s+(-?[\d.]+)px\s+([\d.]+)px/.exec(cs.boxShadow);
    if (!m) return "";
    const c = colour(m[1]);
    if (!c) return "";
    const id = `s${++ids}`;
    defs.push(`<filter id="${id}" x="-20%" y="-20%" width="140%" height="160%"><feDropShadow dx="${m[2]}" dy="${m[3]}" stdDeviation="${num(m[4] / 2)}" flood-color="${c.hex}" flood-opacity="${c.a}"/></filter>`);
    return ` filter="url(#${id})"`;
  }

  function box(el, cs, b) {
    const r = radii(cs, b.width, b.height);
    const bg = colour(cs.backgroundColor);
    if (cs.backgroundImage && cs.backgroundImage !== "none") warnings.push(`image de fond ignorée sur <${el.tagName.toLowerCase()} class="${el.className}">`);
    if (bg) out.push(shape(b.x, b.y, b.width, b.height, r, `${paint(bg)}${shadowFilter(cs)}`));
    const sides = ["Top", "Right", "Bottom", "Left"].map((s) => ({ w: parseFloat(cs[`border${s}Width`]) || 0, c: colour(cs[`border${s}Color`]), st: cs[`border${s}Style`] }));
    const visible = sides.map((s) => s.w > 0 && s.c && s.st !== "none" && s.st !== "hidden");
    if (!visible.some(Boolean)) return;
    const same = visible.every(Boolean) && sides.every((s) => s.w === sides[0].w && s.c.hex === sides[0].c.hex && s.c.a === sides[0].c.a && s.st === sides[0].st);
    if (same) {
      const w = sides[0].w;
      const dash = sides[0].st === "dashed" ? ` stroke-dasharray="${num(w * 4)} ${num(w * 3)}"` : sides[0].st === "dotted" ? ` stroke-dasharray="${w} ${w * 2}" stroke-linecap="round"` : "";
      out.push(shape(b.x + w / 2, b.y + w / 2, b.width - w, b.height - w, r.map((v) => Math.max(0, v - w / 2)), `fill="none" ${paint(sides[0].c, "stroke")} stroke-width="${w}"${dash}`));
      return;
    }
    const [t, ri, bo, l] = sides;
    if (visible[0]) out.push(shape(b.x, b.y, b.width, t.w, [0, 0, 0, 0], paint(t.c)));
    if (visible[2]) out.push(shape(b.x, b.bottom - bo.w, b.width, bo.w, [0, 0, 0, 0], paint(bo.c)));
    if (visible[3]) out.push(shape(b.x, b.y, l.w, b.height, [r[0] ? l.w / 2 : 0, 0, 0, r[3] ? l.w / 2 : 0], paint(l.c)));
    if (visible[1]) out.push(shape(b.right - ri.w, b.y, ri.w, b.height, [0, 0, 0, 0], paint(ri.c)));
  }

  // The baseline of a font, as a share of its size from the top of a line box's content area.
  const baselines = {};
  function baseline(cs) {
    const key = `${cs.fontFamily}|${cs.fontWeight}`;
    if (baselines[key] !== undefined) return baselines[key];
    const probe = document.createElement("div");
    probe.style.cssText = `position:absolute;left:0;top:0;font-family:${cs.fontFamily};font-weight:${cs.fontWeight};font-size:100px;line-height:normal;white-space:nowrap`;
    probe.innerHTML = 'x<span style="display:inline-block;width:0;height:0;vertical-align:baseline"></span>';
    document.body.appendChild(probe);
    const range = document.createRange();
    range.setStart(probe.firstChild, 0);
    range.setEnd(probe.firstChild, 1);
    const top = range.getBoundingClientRect().top;
    const marker = probe.lastChild.getBoundingClientRect().top;
    probe.remove();
    return (baselines[key] = (marker - top) / 100);
  }

  function familyOf(cs) {
    return /plex/i.test(cs.fontFamily) ? "IBM Plex Mono" : "Inter";
  }

  function text(node, cs) {
    const s = node.data;
    if (!s.trim()) return;
    const fill = colour(cs.color);
    if (!fill) return;
    const family = familyOf(cs);
    const weight = family === "Inter" ? Math.round(parseFloat(cs.fontWeight)) : [400, 500, 600].reduce((a, w) => (Math.abs(w - cs.fontWeight) < Math.abs(a - cs.fontWeight) ? w : a), 400);
    const size = parseFloat(cs.fontSize);
    const upper = cs.textTransform === "uppercase";
    const range = document.createRange();
    const lines = [];
    let line = null;
    for (let i = 0; i < s.length; i++) {
      range.setStart(node, i);
      range.setEnd(node, i + 1);
      const rects = range.getClientRects();
      if (rects.length === 0) continue;
      const rc = rects[0];
      const ch = /\s/.test(s[i]) ? " " : s[i];
      if (rc.width === 0 && ch === " ") continue;
      const top = Math.round(rc.top);
      if (!line || Math.abs(line.top - top) > 1 || rc.left < line.right - 1) {
        line = { top, right: rc.right, rectTop: rc.top, glyphs: [] };
        lines.push(line);
      }
      const prev = line.glyphs[line.glyphs.length - 1];
      if (!(ch === " " && prev && prev.ch === " ")) line.glyphs.push({ ch, left: rc.left });
      line.right = rc.right;
    }
    const ratio = baseline(cs);
    const spacing = cs.letterSpacing !== "normal" && parseFloat(cs.letterSpacing) ? ` letter-spacing="${num(parseFloat(cs.letterSpacing))}"` : "";
    const style = cs.fontStyle === "italic" ? ' font-style="italic"' : "";
    for (const l of lines) {
      // Blanks at either end of a line are not drawn; the text starts at its first glyph's box.
      const g = l.glyphs;
      let i0 = 0;
      let i1 = g.length;
      while (i0 < i1 && g[i0].ch === " ") i0++;
      while (i1 > i0 && g[i1 - 1].ch === " ") i1--;
      let t = g.slice(i0, i1).map((x) => x.ch).join("");
      const left = i0 < g.length ? g[i0].left : 0;
      if (!t) continue;
      if (upper) t = t.toLocaleUpperCase("fr");
      const key = family === "Inter" ? "Inter" : `IBM Plex Mono|${weight}`;
      fonts[key] = (fonts[key] ?? "") + t;
      const y = l.rectTop + ratio * size;
      const fam = family === "Inter" ? "Inter" : "IBM Plex Mono";
      out.push(`<text x="${num(left)}" y="${num(y)}" font-family="${fam}" font-size="${num(size)}" font-weight="${weight}" ${paint(fill)}${spacing}${style}>${esc(t)}</text>`);
    }
  }

  function svgCopy(el, b) {
    const clone = el.cloneNode(true);
    const a = [el, ...el.querySelectorAll("*")];
    const c = [clone, ...clone.querySelectorAll("*")];
    a.forEach((src, i) => {
      const dst = c[i];
      if (src.tagName === "style" || src.tagName === "title") { dst.remove(); return; }
      if (i > 0 && src instanceof SVGGraphicsElement) {
        const cs = getComputedStyle(src);
        const f = colour(cs.fill);
        const s = colour(cs.stroke);
        dst.setAttribute("fill", f ? f.hex : "none");
        if (f && f.a < 1) dst.setAttribute("fill-opacity", f.a);
        if (s) { dst.setAttribute("stroke", s.hex); if (s.a < 1) dst.setAttribute("stroke-opacity", s.a); } else if (src.tagName !== "g") dst.setAttribute("stroke", "none");
      }
      for (const n of ["class", "style", "role", "aria-hidden", "aria-label", "data-icon", "focusable"]) dst.removeAttribute?.(n);
    });
    const vb = el.getAttribute("viewBox") ?? `0 0 ${b.width} ${b.height}`;
    const inner = [...clone.childNodes].map((n) => (n.nodeType === 1 ? new XMLSerializer().serializeToString(n) : "")).join("").replace(/ xmlns="http:\/\/www\.w3\.org\/2000\/svg"/g, "");
    out.push(`<svg x="${num(b.x)}" y="${num(b.y)}" width="${num(b.width)}" height="${num(b.height)}" viewBox="${vb}"${el.getAttribute("preserveAspectRatio") ? ` preserveAspectRatio="${el.getAttribute("preserveAspectRatio")}"` : ""}>${inner}</svg>`);
  }

  function walk(el) {
    const cs = getComputedStyle(el);
    if (cs.display === "none" || cs.visibility === "hidden" || el.tagName === "SCRIPT" || el.tagName === "TEMPLATE") return;
    let open = 0;
    if (parseFloat(cs.opacity) < 1) { out.push(`<g opacity="${num(parseFloat(cs.opacity))}">`); open++; }
    if (cs.transform && cs.transform !== "none") warnings.push(`transformation ignorée sur <${el.tagName.toLowerCase()} class="${el.className}">`);
    const box0 = el.getBoundingClientRect();
    if (el instanceof SVGSVGElement) { svgCopy(el, box0); while (open--) out.push("</g>"); return; }
    if (!(el instanceof SVGElement)) box(el, cs, box0);
    if (cs.overflowX !== "visible" || cs.overflowY !== "visible") {
      const id = `c${++ids}`;
      defs.push(`<clipPath id="${id}">${shape(box0.x, box0.y, box0.width, box0.height, radii(cs, box0.width, box0.height), "")}</clipPath>`);
      out.push(`<g clip-path="url(#${id})">`);
      open++;
    }
    for (const child of el.childNodes) {
      if (child.nodeType === 3) text(child, cs);
      else if (child.nodeType === 1) walk(child);
    }
    while (open--) out.push("</g>");
  }

  walk(document.documentElement);
  const title = document.title;
  const desc = document.querySelector('meta[name="description"]')?.content ?? "";
  return { width, height, title, desc, defs: defs.join(""), body: out.join("\n"), fonts, warnings: [...new Set(warnings)] };
}
