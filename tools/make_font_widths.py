#!/usr/bin/env python3
"""Writes src/fontwidths.go: how wide letters are in the fonts of OpenTTD.

Usage: tools/make_font_widths.py FOLDER_WITH_TTF > src/fontwidths.go   (needs fonttools)
The second table of that file, webWidths, is not made here. It has to be kept when the first one is replaced.
"""
import json
import sys

from fontTools.ttLib import TTFont

print("package main\n\n// Made by tools/make_font_widths.py. Widths in pixels at the size 100 %, with the letters that have them.\n")
print("var fontWidths = []map[int]string{")
for name in ("Sans", "Serif", "Mono", "Small"):  # the order of msgFonts
    f = TTFont(f"{sys.argv[1]}/OpenTTD-{name}.ttf")
    cmap, hmtx, widths = f.getBestCmap(), f["hmtx"], {}
    for c in sorted(cmap):
        if 32 <= c < 0x2100 and not 0x2000 <= c < 0x2010:
            widths.setdefault(round(hmtx[cmap[c]][0] / 100), []).append(chr(c))
    if name == "Mono":
        widths = {8: []}  # all the same
    print("\t{ // " + name)
    for w in sorted(widths):
        print(f"\t\t{w}: {json.dumps(''.join(widths[w]), ensure_ascii=True)},")
    print("\t},")
print("}")
