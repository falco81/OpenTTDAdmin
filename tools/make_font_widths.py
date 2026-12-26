#!/usr/bin/env python3
"""Writes src/fontwidths.go: how wide letters are in the fonts of OpenTTD.

Usage: tools/make_font_widths.py FOLDER_WITH_TTF > src/fontwidths.go   (needs fonttools and uharfbuzz)
The last table of that file, webWidths, is not made here. It has to be kept when the others are replaced.
"""
import json
import sys

import uharfbuzz as hb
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

print("\n// How much closer (or farther) a letter is when another one follows it: first letters, then the change with the second ones.\n")
print("var fontKerning = []map[string]map[int]string{")
for name in ("Sans", "Serif"):  # the others have none
    path = f"{sys.argv[1]}/OpenTTD-{name}.ttf"
    f, font = TTFont(path), hb.Font(hb.Face(hb.Blob.from_file_path(path)))
    cmap, hmtx, rows = f.getBestCmap(), f["hmtx"], {}
    letters = [chr(c) for c in sorted(cmap) if 32 <= c < 0x250 or 0x370 <= c < 0x530 or 0x2010 <= c < 0x2100]
    for a in letters:
        text, row = "".join(a + b + "\n" for b in letters), {}
        buffer = hb.Buffer()
        buffer.add_str(text)
        buffer.guess_segment_properties()
        hb.shape(font, buffer)
        for info, place in zip(buffer.glyph_infos, buffer.glyph_positions):
            closer = round((place.x_advance - hmtx[f.getGlyphName(info.codepoint)][0]) / 100)
            if info.cluster % 3 == 0 and closer:
                row.setdefault(closer, []).append(text[info.cluster + 1])
        if row:
            rows.setdefault(tuple(sorted((k, "".join(v)) for k, v in row.items())), []).append(a)
    print("\t{ // " + name)
    for row, first in rows.items():
        print(f"\t\t{json.dumps(''.join(first))}: {{")
        for k, v in row:
            print(f"\t\t\t{k}: {json.dumps(v)},")
        print("\t\t},")
    print("\t},")
print("}")
