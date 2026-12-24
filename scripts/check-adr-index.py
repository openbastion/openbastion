#!/usr/bin/env python3
"""Vérifie que docs/adr/README.md dit la vérité sur les fichiers d'ADR.

Les deux index du README (par catégorie, et numérique) sont tenus à la main. Ce
contrôle refuse tout écart avec les fichiers NNNN-*.md du dossier :

- chaque fichier d'ADR apparaît une fois, et une seule, dans les catégories, et
  une fois dans l'index numérique ; aucune ligne ne cite un ADR sans fichier, et
  chaque lien pointe vers le nom exact du fichier ;
- le tableau des catégories nomme les sections dans leur ordre, et chaque
  compteur égale le nombre de lignes de sa section ;
- la colonne « Ordre » va de 1 à n dans chaque section ;
- l'index numérique est trié, et la catégorie qu'il donne à un ADR est la section
  où ce dernier est rangé ;
- aucune ligne d'un index ne s'est égarée dans l'autre.

Usage : check-adr-index.py [chemin/vers/README.md]   (défaut : docs/adr/README.md)
Sortie 0 si l'index est cohérent, 1 sinon (chaque écart sur stderr).
Bibliothèque standard seulement.
"""

import os
import re
import sys

ADR_FILE = re.compile(r"^(\d{4})-.+\.md$")
CATEGORY_ROW = re.compile(r"^\| (\d+) \| \[([^\]]+)\]\(#[^)]*\) \| (\d+) \|\s*$")
SECTION = re.compile(r"^### (\d+)\. (.+?)\s*$")
SECTION_ROW = re.compile(r"^\| (\d+) \| \[ADR-(\d{4})\]\(([^)]+)\) \|")
NUMERIC_ROW = re.compile(r"^\| \[ADR-(\d{4})\]\(([^)]+)\) \|.* \| ([^|]+?) \|\s*$")
ANY_ADR_ROW = re.compile(r"^\|.*\[ADR-\d{4}\]")


def check(readme):
    errors = []
    adr_dir = os.path.dirname(os.path.abspath(readme))
    files = {}
    for name in sorted(os.listdir(adr_dir)):
        m = ADR_FILE.match(name)
        if m:
            if m.group(1) in files:
                errors.append(f"deux fichiers portent le numéro {m.group(1)} : {files[m.group(1)]} et {name}")
            files[m.group(1)] = name

    with open(readme, encoding="utf-8") as f:
        lines = f.read().split("\n")

    part = None  # "categories" (tableau et sections) ou "numeric"
    categories = []  # (numéro, nom, compteur, ligne)
    sections = []  # [numéro, nom, [(ordre, adr, lien, ligne)]]
    numeric = []  # (adr, lien, catégorie, ligne)
    for i, line in enumerate(lines, 1):
        if line.startswith("## "):
            title = line[3:].strip().lower()
            part = "categories" if title == "index par catégorie" else "numeric" if title == "index numérique" else None
            continue
        if part == "categories":
            m = SECTION.match(line)
            if m:
                sections.append([int(m.group(1)), m.group(2), []])
                continue
            m = CATEGORY_ROW.match(line)
            if m and not sections:
                categories.append((int(m.group(1)), m.group(2), int(m.group(3)), i))
                continue
            m = SECTION_ROW.match(line)
            if m and sections:
                sections[-1][2].append((int(m.group(1)), m.group(2), m.group(3), i))
                continue
            if ANY_ADR_ROW.match(line):
                errors.append(f"ligne {i} : ligne d'ADR hors d'une section de catégorie, ou d'une forme inattendue")
        elif part == "numeric":
            m = NUMERIC_ROW.match(line)
            if m:
                numeric.append((m.group(1), m.group(2), m.group(3).strip(), i))
            elif ANY_ADR_ROW.match(line):
                errors.append(f"ligne {i} : ligne d'ADR de forme inattendue dans l'index numérique")
        elif ANY_ADR_ROW.match(line):
            errors.append(f"ligne {i} : ligne d'ADR hors des deux index")

    if not sections:
        errors.append("aucune section « ### N. » dans l'index par catégorie")
    if not numeric:
        errors.append("index numérique absent ou vide")

    # Le tableau des catégories, face aux sections.
    if len(categories) != len(sections):
        errors.append(f"le tableau des catégories a {len(categories)} lignes pour {len(sections)} sections")
    for k, (num, name, count, i) in enumerate(categories, 1):
        if num != k:
            errors.append(f"ligne {i} : catégorie numérotée {num}, attendu {k}")
    for k, (num, name, rows) in enumerate(sections, 1):
        if num != k:
            errors.append(f"section « {name} » numérotée {num}, attendu {k}")
    for (cnum, cname, count, i), (snum, sname, rows) in zip(categories, sections):
        if cname != sname:
            errors.append(f"ligne {i} : catégorie « {cname} », mais la section {snum} s'appelle « {sname} »")
        if count != len(rows):
            errors.append(f"ligne {i} : « {cname} » compte {count} ADR, sa section en range {len(rows)}")

    # Les sections : ordre, fichiers, unicité.
    section_of = {}
    for num, name, rows in sections:
        for k, (order, adr, link, i) in enumerate(rows, 1):
            if order != k:
                errors.append(f"ligne {i} : ADR-{adr} a l'ordre {order} dans « {name} », attendu {k}")
            if adr not in files:
                errors.append(f"ligne {i} : ADR-{adr} n'a pas de fichier dans {adr_dir}")
            elif link != files[adr]:
                errors.append(f"ligne {i} : le lien d'ADR-{adr} vise {link}, le fichier est {files[adr]}")
            section_of.setdefault(adr, []).append(name)
    for adr, names in sorted(section_of.items()):
        if len(names) > 1:
            errors.append(f"ADR-{adr} est rangé dans plusieurs catégories : {', '.join(names)}")
    for adr in sorted(set(files) - set(section_of)):
        errors.append(f"ADR-{adr} n'est rangé dans aucune catégorie")
    total = sum(count for _, _, count, _ in categories)
    if total != len(files):
        errors.append(f"la somme des compteurs vaut {total}, pour {len(files)} fichiers d'ADR")

    # L'index numérique.
    ids = [adr for adr, _, _, _ in numeric]
    if ids != sorted(ids):
        errors.append("l'index numérique n'est pas trié par numéro")
    seen = set()
    for adr, link, category, i in numeric:
        if adr in seen:
            errors.append(f"ligne {i} : ADR-{adr} figure deux fois dans l'index numérique")
        seen.add(adr)
        if adr not in files:
            errors.append(f"ligne {i} : ADR-{adr} n'a pas de fichier dans {adr_dir}")
            continue
        if link != files[adr]:
            errors.append(f"ligne {i} : le lien d'ADR-{adr} vise {link}, le fichier est {files[adr]}")
        placed = section_of.get(adr, [])
        if len(placed) == 1 and category != placed[0]:
            errors.append(f"ligne {i} : l'index numérique range ADR-{adr} en « {category} », sa section est « {placed[0]} »")
    for adr in sorted(set(files) - seen):
        errors.append(f"ADR-{adr} manque dans l'index numérique")

    return errors, len(files), len(sections)


def main(argv):
    readme = argv[1] if len(argv) > 1 else os.path.join("docs", "adr", "README.md")
    errors, nfiles, nsections = check(readme)
    for e in errors:
        print(f"adr-index-check: {e}", file=sys.stderr)
    if errors:
        print(f"adr-index-check: {len(errors)} écart(s) dans {readme}", file=sys.stderr)
        return 1
    print(f"adr-index-check: {nfiles} ADR, {nsections} catégories, les deux index sont cohérents")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
