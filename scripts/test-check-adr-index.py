#!/usr/bin/env python3
"""Banc de scripts/check-adr-index.py : l'index réel passe, et chaque écart échoue.

Chaque cas copie docs/adr dans un dossier temporaire, y introduit un seul écart,
et exige que le contrôle sorte en 1 avec le message attendu. Un contrôle qui
accepterait l'écart ferait échouer le banc. Bibliothèque standard seulement.
"""

import os
import re
import shutil
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(HERE)
CHECKER = os.path.join(HERE, "check-adr-index.py")
ADR_DIR = os.path.join(REPO, "docs", "adr")


def run(readme):
    return subprocess.run([sys.executable, CHECKER, readme], capture_output=True, text=True)


def first(lines, pattern, start=0):
    for i in range(start, len(lines)):
        if re.match(pattern, lines[i]):
            return i
    raise AssertionError(f"aucune ligne ne correspond à {pattern!r} dans l'index réel")


# Chaque mutation reçoit (lignes du README, dossier) et modifie l'une ou l'autre.
def drop_category_row(lines, d):
    del lines[first(lines, r"^\| \d+ \| \[ADR-0004\]")]


def duplicate_in_other_section(lines, d):
    row = lines[first(lines, r"^\| \d+ \| \[ADR-0004\]")]
    lines.insert(first(lines, r"^\| 1 \| \[ADR-0001\]"), row)


def wrong_counter(lines, d):
    i = first(lines, r"^\| 1 \| \[[^\]]+\]\(#")
    lines[i] = re.sub(r"\| (\d+) \|$", lambda m: f"| {int(m.group(1)) + 1} |", lines[i])


def repeated_order(lines, d):
    i = first(lines, r"^\| 2 \| \[ADR-")
    lines[i] = lines[i].replace("| 2 |", "| 1 |", 1)


def unsorted_numeric(lines, d):
    i = first(lines, r"^\| \[ADR-0001\]", first(lines, r"^## Index numérique"))
    lines[i], lines[i + 1] = lines[i + 1], lines[i]


def drop_numeric_row(lines, d):
    del lines[first(lines, r"^\| \[ADR-0004\]")]


def wrong_numeric_category(lines, d):
    i = first(lines, r"^\| \[ADR-0004\]")
    lines[i] = re.sub(r"\| [^|]+ \|$", "| Catégorie inventée |", lines[i])


def apostrophe_in_numeric_category(lines, d):
    i = first(lines, r"^\| \[ADR-\d{4}\].*\| Chaîne d'audit \|$")
    lines[i] = lines[i].replace("Chaîne d'audit |", "Chaîne d’audit |")


def numeric_row_in_section(lines, d):
    row = lines.pop(first(lines, r"^\| \[ADR-0004\]"))
    lines.insert(first(lines, r"^\| 1 \| \[ADR-0001\]") + 1, row)


def wrong_link(lines, d):
    i = first(lines, r"^\| \d+ \| \[ADR-0004\]")
    lines[i] = re.sub(r"\]\([^)]+\)", "](0004-ancien-nom.md)", lines[i], count=1)


def renamed_category(lines, d):
    i = first(lines, r"^\| 1 \| \[[^\]]+\]\(#")
    lines[i] = re.sub(r"\[[^\]]+\]", "[Autre nom]", lines[i], count=1)


def new_file_unindexed(lines, d):
    with open(os.path.join(d, "9999-nouvel-adr.md"), "w", encoding="utf-8") as f:
        f.write("# ADR-9999 — Nouvel ADR\n")


def deleted_file(lines, d):
    for name in os.listdir(d):
        if name.startswith("0004-"):
            os.remove(os.path.join(d, name))


CASES = [
    (drop_category_row, "ADR-0004 n'est rangé dans aucune catégorie"),
    (duplicate_in_other_section, "ADR-0004 est rangé dans plusieurs catégories"),
    (wrong_counter, "sa section en range"),
    (repeated_order, "attendu 2"),
    (unsorted_numeric, "n'est pas trié"),
    (drop_numeric_row, "ADR-0004 manque dans l'index numérique"),
    (wrong_numeric_category, "range ADR-0004 en « Catégorie inventée »"),
    (apostrophe_in_numeric_category, "en « Chaîne d’audit »"),
    (numeric_row_in_section, "hors d'une section de catégorie"),
    (wrong_link, "le lien d'ADR-0004 vise 0004-ancien-nom.md"),
    (renamed_category, "catégorie « Autre nom »"),
    (new_file_unindexed, "ADR-9999 n'est rangé dans aucune catégorie"),
    (deleted_file, "ADR-0004 n'a pas de fichier"),
]


def main():
    failures = []
    real = run(os.path.join(ADR_DIR, "README.md"))
    if real.returncode != 0:
        failures.append(f"l'index réel est refusé :\n{real.stderr}")

    with tempfile.TemporaryDirectory() as tmp:
        for mutate, expected in CASES:
            d = os.path.join(tmp, mutate.__name__)
            shutil.copytree(ADR_DIR, d)
            readme = os.path.join(d, "README.md")
            with open(readme, encoding="utf-8") as f:
                lines = f.read().split("\n")
            mutate(lines, d)
            with open(readme, "w", encoding="utf-8") as f:
                f.write("\n".join(lines))
            result = run(readme)
            if result.returncode != 1:
                failures.append(f"{mutate.__name__} : sortie {result.returncode}, attendu 1")
            elif expected not in result.stderr:
                failures.append(f"{mutate.__name__} : message attendu « {expected} » absent de :\n{result.stderr}")

    for failure in failures:
        print(f"test-check-adr-index: {failure}", file=sys.stderr)
    if failures:
        return 1
    print(f"test-check-adr-index: l'index réel passe, et les {len(CASES)} écarts sont refusés")
    return 0


if __name__ == "__main__":
    sys.exit(main())
