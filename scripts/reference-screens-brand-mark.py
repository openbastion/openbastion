#!/usr/bin/env python3
"""Put the product mark in the reference screens extracted from Figma (ADR-0216).

The Figma board draws the reference board's symbol (a layered tower with a padlock) in every layer
named « Symbole ». The product keeps the checked shield of AppBrandMark instead: this replaces the
content of each « Symbole » layer with that mark, centred on the old drawing, in the variant of
web/packages/design-tokens/brand/ its context calls for:

- colour: the blue tile (openbastion-symbol.svg), on light and dark grounds alike; the cyan tile
  (openbastion-symbol-dark.svg) only where the identity board shows its « Couleur · sombre » variant;
- below 48 px, the small-size drawing (openbastion-symbol-small.svg: thicker stroke, rounder tile);
- mono (no cyan in the old drawing): the shield alone, navy or white (openbastion-mark*.svg).

The old drawing fills 11/16 of its Figma frame (the board's scale row: 16 px -> 11 px), so the tile
takes that frame. On the identity board's showcase supports, it takes the old drawing's place.

Run it after scripts/figma-reference-screens.py, on its output directory. It only reads and writes
the SVG files given; already replaced layers are left as they are.

    python3 -I scripts/reference-screens-brand-mark.py docs/ui/reference-screens
"""
import re
import sys
from pathlib import Path

SHIELD = "M12 3 4.5 6v5.4c0 4.4 3.1 8.2 7.5 9.6 4.4-1.4 7.5-5.2 7.5-9.6V6L12 3Z"
CHECK = "m9.4 12.2 1.9 1.9 3.5-3.8"
FRAME = 16 / 11
NOTE = ("<!-- Les calques « Symbole » portent la marque du produit (ADR-0216, 19 décembre 2026) à la place "
        "du symbole de la planche ; le reste du cadre est l'extraction Figma. -->")
LAYER = re.compile(r'<g id="(Symbole(?:_\d+)?)"[^>]*>')


def num(v):
    return f"{v:.4f}".rstrip("0").rstrip(".")


def group_end(text, start):
    """Start of the closing tag of the <g> element opened at start."""
    depth = 0
    for m in re.finditer(r"<g\b[^>]*?(/?)>|</g>", text[start:]):
        if m.group(0) == "</g>":
            depth -= 1
            if depth == 0:
                return start + m.start()
        elif m.group(1) != "/":
            depth += 1
    raise ValueError("unclosed <g>")


def bbox(inner):
    """Bounding box of the old drawing. Figma writes absolute M, L, H, V, C and Z commands only."""
    xs, ys = [], []
    for d in re.findall(r' d="([^"]+)"', inner):
        if re.search(r"[a-yA-Y]", re.sub(r"[MLHVCZ]", "", d)):
            raise ValueError("unexpected path command in " + d[:40])
        x = y = 0.0
        for cmd, args in re.findall(r"([MLHVCZ])([^MLHVCZ]*)", d):
            v = [float(n) for n in re.findall(r"-?\d*\.?\d+(?:e-?\d+)?", args)]
            if cmd == "H":
                for x in v:
                    xs.append(x); ys.append(y)
            elif cmd == "V":
                for y in v:
                    xs.append(x); ys.append(y)
            elif cmd in "MLC":
                for i in range(0, len(v), 2):
                    x, y = v[i], v[i + 1]
                    xs.append(x); ys.append(y)
    return min(xs), min(ys), max(xs) - min(xs), max(ys) - min(ys)


def mark(inner, suffix, dark_variant):
    fills = set(re.findall(r'fill="([^"]+)"', inner))
    cyan, light = "#00D1FF" in fills, "#0B1F3B" in fills
    x, y, w, h = bbox(inner)
    cx, cy = x + w / 2, y + h / 2
    paths = f'<path d="{SHIELD}"/><path d="{CHECK}"/>'
    if not cyan:
        stroke = "#0B1F3B" if light else "#FFFFFF"
        k = 0.6 * h / 18  # the shield is 18 units tall on the 24 grid
        body = (f'<g transform="translate({num(cx - 12 * k)} {num(cy - 12 * k)}) scale({num(k)})" fill="none" '
                f'stroke="{stroke}" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">{paths}</g>')
    else:
        size = max(w, h) * FRAME
        if size > 100:
            size = max(w, h)
        x0, y0 = cx - size / 2, cy - size / 2
        tile, stroke = ("#00D1FF", "#0B1F3B") if dark_variant else ("#0B5ED7", "#FFFFFF")
        if size < 48:
            k, radius, offset, scale, width = size / 32, 7, 3.52, 1.04, "2.5"
        else:
            k, radius, offset, scale, width = size / 256, 42.6667, 64, 5.33333, "1.9"
        body = (f'<rect x="{num(x0)}" y="{num(y0)}" width="{num(size)}" height="{num(size)}" rx="{num(radius * k)}" fill="{tile}"/>'
                f'<g transform="translate({num(x0 + offset * k)} {num(y0 + offset * k)}) scale({num(scale * k)})" fill="none" '
                f'stroke="{stroke}" stroke-width="{width}" stroke-linecap="round" stroke-linejoin="round">{paths}</g>')
    return f'\n<g id="Marque OpenBastion{suffix}">{body}</g>\n'


def replace(path):
    text = path.read_text(encoding="utf-8")
    count, pos = 0, 0
    while (m := LAYER.search(text, pos)):
        end = group_end(text, m.start())
        inner = text[m.end():end]
        pos = m.end()
        if 'id="Marque OpenBastion' in inner:
            continue
        layer = m.group(1)
        dark_variant = path.name == "openbastion-identite-ressources.svg" and layer == "Symbole_2"  # « Couleur · sombre »
        text = text[:m.end()] + mark(inner, layer[len("Symbole"):], dark_variant) + text[end:]
        count += 1
    if count and NOTE not in text:
        first = text.index("-->") + 3
        text = text[:first] + "\n" + NOTE + text[first:]
    path.write_text(text, encoding="utf-8")
    return count


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: reference-screens-brand-mark.py <directory of reference SVGs>")
    files = sorted(Path(sys.argv[1]).glob("*.svg"))
    total = sum(replace(f) for f in files)
    print(f"{total} « Symbole » layers given the product mark, in {len(files)} files")
