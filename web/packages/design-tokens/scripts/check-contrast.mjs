import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const css = ["foundation.css", "primitives.css", "styles.css"].map((f) => readFileSync(resolve(root, f), "utf8")).join("\n");

function declarations(selector) {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const match = css.match(new RegExp(`${escaped}\\s*\\{([\\s\\S]*?)\\n\\}`, "m"));
  if (!match) throw new Error(`Missing token block: ${selector}`);
  const values = new Map();
  for (const line of match[1].split("\n")) {
    const declaration = line.match(/^\s*(--[\w-]+)\s*:\s*([^;]+);/);
    if (declaration) values.set(declaration[1], declaration[2].trim());
  }
  return values;
}

function resolveValue(name, values, seen = new Set()) {
  if (seen.has(name)) throw new Error(`Circular token reference: ${name}`);
  const raw = values.get(name);
  if (!raw) throw new Error(`Missing token: ${name}`);
  const reference = raw.match(/^var\((--[\w-]+)\)$/);
  if (!reference) return raw;
  seen.add(name);
  return resolveValue(reference[1], values, seen);
}

function rgb(token, values) {
  const value = resolveValue(token, values);
  const match = value.match(/^#([\da-f]{6})$/i);
  if (!match) throw new Error(`${token} must resolve to an opaque six-digit hex color, got ${value}`);
  const channels = [0, 2, 4].map((offset) => Number.parseInt(match[1].slice(offset, offset + 2), 16) / 255);
  return channels.map((channel) => channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4);
}

function luminance(color) {
  return 0.2126 * color[0] + 0.7152 * color[1] + 0.0722 * color[2];
}

function contrast(foreground, background, values) {
  const first = luminance(rgb(foreground, values));
  const second = luminance(rgb(background, values));
  const [lighter, darker] = first >= second ? [first, second] : [second, first];
  return (lighter + 0.05) / (darker + 0.05);
}

const pairs = [
  ["texte principal", "--ob-color-text-primary", "--ob-color-bg-surface", 4.5],
  ["texte secondaire", "--ob-color-text-secondary", "--ob-color-bg-surface", 4.5],
  // The help texts: on every surface a screen puts them on, not only the white card.
  ["texte tertiaire", "--ob-color-text-tertiary", "--ob-color-bg-surface", 4.5],
  ["texte tertiaire sur le fond de page", "--ob-color-text-tertiary", "--ob-color-bg-canvas", 4.5],
  ["texte tertiaire sur surface atténuée", "--ob-color-text-tertiary", "--ob-color-bg-surface-muted", 4.5],
  ["texte tertiaire sur surface discrète", "--ob-color-text-tertiary", "--ob-color-bg-surface-subtle", 4.5],
  ["texte tertiaire sur ligne d'accent", "--ob-color-text-tertiary", "--ob-color-accent-subtle", 4.5],
  ["accent", "--ob-color-accent", "--ob-color-bg-surface", 4.5],
  ["succès", "--ob-color-status-success", "--ob-color-bg-surface", 4.5],
  ["avertissement", "--ob-color-status-warning", "--ob-color-bg-surface", 4.5],
  ["danger", "--ob-color-status-danger", "--ob-color-bg-surface", 4.5],
  ["bordure de contrôle", "--ob-color-border-control", "--ob-color-bg-surface", 3],
  ["focus", "--ob-color-focus", "--ob-color-bg-surface", 3],
  ["texte sur action primaire", "--ob-color-text-on-accent", "--ob-color-accent", 4.5],
  ["texte navigation", "--ob-color-chrome-text", "--ob-color-chrome-background", 4.5],
  ["texte secondaire navigation", "--ob-color-chrome-muted", "--ob-color-chrome-background", 4.5],
  ["accent navigation", "--ob-color-chrome-accent", "--ob-color-chrome-background", 4.5],
  ["accent navigation active", "--ob-color-chrome-accent", "--ob-color-chrome-accent-subtle", 4.5],
  ["fil d'Ariane topbar", "--ob-color-shell-topbar-muted", "--ob-color-shell-topbar-background", 4.5],
  ["texte principal topbar", "--ob-color-shell-topbar-text", "--ob-color-shell-topbar-background", 4.5],
  ["lien footer shell", "--ob-color-shell-topbar-link", "--ob-color-shell-topbar-background", 4.5],
  ["badge info", "--ob-color-accent", "--ob-color-accent-subtle", 4.5],
  ["badge succès", "--ob-color-status-success", "--ob-color-status-success-subtle", 4.5],
  ["badge avertissement", "--ob-color-status-warning", "--ob-color-status-warning-subtle", 4.5],
  ["badge danger", "--ob-color-status-danger", "--ob-color-status-danger-subtle", 4.5],
  ["badge neutre", "--ob-color-text-secondary", "--ob-color-bg-surface-subtle", 4.5],
];

// The sign-in page of each application (ADR-0168): blue for the User Portal, the :root values;
// orange for the Admin UI, under [data-portal="admin"].
const loginPairs = [
  ["texte sur action de connexion", "--ob-color-login-panel-text", "--ob-color-login-primary", 4.5],
  ["texte sur action de connexion survolée", "--ob-color-login-panel-text", "--ob-color-login-primary-strong", 4.5],
  ["accent de connexion", "--ob-color-login-accent", "--ob-color-login-surface", 4.5],
  ["badge de l'application", "--ob-color-login-accent", "--ob-color-login-header", 4.5],
  ["texte de connexion", "--ob-color-login-text", "--ob-color-login-surface", 4.5],
  ["texte secondaire de connexion", "--ob-color-login-muted", "--ob-color-login-surface", 4.5],
  ["accroche du panneau", "--ob-color-login-panel-accent", "--ob-color-login-panel", 4.5],
  ["texte du panneau", "--ob-color-login-panel-muted", "--ob-color-login-panel", 4.5],
  ["pied du panneau", "--ob-color-login-panel-footer", "--ob-color-login-panel", 4.5],
  ["corps du panneau", "--ob-color-login-panel-body", "--ob-color-login-panel", 4.5],
  ["garanties sur leur carte", "--ob-color-login-panel-body", "--ob-color-login-panel-raised", 4.5],
  ["texte d'assurance", "--ob-color-login-assurance-text", "--ob-color-login-assurance", 4.5],
];

const lightValues = declarations(":root");
for (const [theme, selector] of [["clair", null], ["sombre", ':root[data-theme="dark"]']]) {
  const values = selector ? new Map([...lightValues, ...declarations(selector)]) : lightValues;
  for (const [label, foreground, background, minimum] of pairs) {
    const actual = contrast(foreground, background, values);
    if (actual + 0.005 < minimum) {
      throw new Error(`${theme}: ${label} ${actual.toFixed(2)}:1 < ${minimum}:1`);
    }
    process.stdout.write(`${theme}: ${label} ${actual.toFixed(2)}:1 (>= ${minimum}:1)\n`);
  }
  for (const [portal, portalSelector] of [["portail", null], ["administration", '[data-portal="admin"]']]) {
    const scoped = portalSelector ? new Map([...values, ...declarations(portalSelector)]) : values;
    for (const [label, foreground, background, minimum] of loginPairs) {
      const actual = contrast(foreground, background, scoped);
      if (actual + 0.005 < minimum) {
        throw new Error(`${theme}, ${portal}: ${label} ${actual.toFixed(2)}:1 < ${minimum}:1`);
      }
      process.stdout.write(`${theme}, ${portal}: ${label} ${actual.toFixed(2)}:1 (>= ${minimum}:1)\n`);
    }
  }
}
