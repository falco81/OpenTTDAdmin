#!/usr/bin/env python3
"""Writes gamescript/lang/english.txt, the styles of messages in the game.

A game script cannot send colours in a plain text, only in strings of its own language file. A message
is therefore put together from pieces: STR_T<n> is one piece of text in one style, STR_G joins three of
them and STR_M<k> joins k such groups. A string can have at most 32 parameters. src/messages.go counts n in the same order, so the lists below must not be reordered.
"""
import pathlib

FONTS = ['NORMAL_FONT', 'BIG_FONT', 'MONO_FONT', 'TINY_FONT']
COLOURS = ['BLACK', 'GRAY', 'SILVER', 'RED', 'BROWN', 'LTBROWN', 'ORANGE', 'GOLD', 'YELLOW', 'GREEN', 'DKGREEN',
           'BLUE', 'LTBLUE', 'DKBLUE', 'PURPLE', 'CREAM']
ICONS = [None, 'TRAIN', 'BUS', 'LORRY', 'PLANE', 'SHIP', 'CHECKMARK', 'CROSS', 'TOWN_ICON', 'CITY_ICON']
GROUPS = 27

out = ['# Written by tools/make_script_texts.py']
n = 0
for font in FONTS:
    for colour in COLOURS:
        for icon in ICONS:
            # Only the normal font has the icons.
            text = '{%s}{%s}' % (font, colour) if icon is None else '{NORMAL_FONT}{%s}{%s}{%s}' % (colour, icon, font)
            for end in ('', '{}'):
                out.append(f'STR_T{n}:{text}{{RAW_STRING}}{end}')
                n += 1
out.append('STR_G:' + '{STRING1}' * 3)
for k in range(1, GROUPS + 1):
    out.append(f'STR_M{k}:' + '{STRING6}' * k)
p = pathlib.Path(__file__).resolve().parent.parent / 'gamescript' / 'lang' / 'english.txt'
p.parent.mkdir(exist_ok=True)
p.write_text('\n'.join(out) + '\n')
