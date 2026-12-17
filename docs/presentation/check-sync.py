# SPDX-License-Identifier: GPL-3.0-or-later

"""Checks that the English and pt-BR presentations have the same slides and layout."""
import json
import re
import sys
from pathlib import Path

root = Path(__file__).parent
en, pt = root / "project", root / "pt-BR" / "project"


def read(path):
    return path.read_text(encoding="utf-8")


def tags(path):
    return re.findall(r"<[^>]+>", read(path).replace(' lang="pt-BR"', ""))


errors = []
order = json.loads(read(en / "deck.json"))["order"]
if json.loads(read(pt / "deck.json"))["order"] != order:
    errors.append("deck.json: slide order differs")
if read(en / "deck.css") != read(pt / "deck.css"):
    errors.append("deck.css differs")
for folder in (en, pt):
    if {p.stem for p in (folder / "slides").glob("*.html")} != set(order):
        errors.append(f"{folder.relative_to(root)}: slide files do not match the order")
if not errors:
    errors = [f"{s}: layout differs" for s in order
              if tags(en / "slides" / f"{s}.html") != tags(pt / "slides" / f"{s}.html")]

print("\n".join(errors) or f"In sync: {len(order)} slides")
sys.exit(bool(errors))
