# SPDX-License-Identifier: AGPL-3.0-only
"""Writes one mockup SVG with the font subsets it uses embedded (WOFF2, data: URLs).

Called by scripts/proposition-ui-ux-maquettes.mjs:
  python3 -I scripts/proposition-ui-ux-polices.py <page.json> <fonts-dir> <out.svg>

Inter is the product's variable font (web/packages/design-tokens/fonts/InterVariable.woff2): the
subset keeps its axes, so each <text> draws at its own weight and optical size as in the browser.
IBM Plex Mono is embedded per weight. The name records are kept: they carry the OFL copyright and
licence (docs/ui/reference-screens/fonts/).
"""
import base64
import io
import json
import os
import sys

from fontTools import subset
from fontTools.ttLib import TTFont

page_path, fonts_dir, out_path = sys.argv[1:4]
page = json.load(open(page_path, encoding="utf-8"))

files = {
    "Inter": ("InterVariable.woff2", "Inter", "100 900"),
    "IBM Plex Mono|400": ("IBMPlexMono-Regular.woff2", "IBM Plex Mono", "400"),
    "IBM Plex Mono|500": ("IBMPlexMono-Medium.woff2", "IBM Plex Mono", "500"),
    "IBM Plex Mono|600": ("IBMPlexMono-SemiBold.woff2", "IBM Plex Mono", "600"),
}


def woff2_subset(path, text):
    font = TTFont(path)
    options = subset.Options()
    options.flavor = "woff2"
    options.layout_features = ["kern", "liga", "calt", "ccmp", "locl", "mark", "mkmk", "case", "tnum"]
    options.name_IDs = ["*"]
    options.notdef_outline = True
    sub = subset.Subsetter(options)
    sub.populate(text=text + " ")
    sub.subset(font)
    buf = io.BytesIO()
    font.flavor = "woff2"
    font.save(buf)
    return buf.getvalue()


faces = []
for key in sorted(page["fonts"]):
    name, family, weight = files[key]
    data = woff2_subset(os.path.join(fonts_dir, name), "".join(sorted(set(page["fonts"][key]))))
    faces.append(
        "@font-face{font-family:'%s';font-weight:%s;src:url(data:font/woff2;base64,%s) format('woff2')}"
        % (family, weight, base64.b64encode(data).decode("ascii"))
    )


def esc(s):
    return s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")


w, h = page["width"], page["height"]
svg = (
    f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}" viewBox="0 0 {w} {h}" role="img" aria-labelledby="title desc">\n'
    f'<title id="title">{esc(page["title"])}</title>\n<desc id="desc">{esc(page["desc"])}</desc>\n'
    "<!-- Généré par scripts/proposition-ui-ux-maquettes.mjs depuis docs/ui/proposition-ui-ux/sources/ : ne pas retoucher ici. -->\n"
    f'<defs><style>{"".join(faces)}</style>{page["defs"]}</defs>\n'
    f'<g text-rendering="geometricPrecision">\n{page["body"]}\n</g>\n</svg>\n'
)
with open(out_path, "w", encoding="utf-8") as f:
    f.write(svg)
