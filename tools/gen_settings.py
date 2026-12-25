#!/usr/bin/env python3
"""Generate settings metadata (settings.json) from an OpenTTD source tree.

Usage: gen_settings.py <openttd-source> <setting-dump> <output.json>

<setting-dump> holds the console output of "setting <name>" for every setting,
which supplies the real numeric limits and defaults of the running version.
"""
import collections, glob, json, os, re, sys

src, dump, out = sys.argv[1:4]

def lang(name):
    order, texts = [], {}
    for line in open(f"{src}/src/lang/{name}.txt", encoding="utf-8"):
        m = re.match(r"^(STR_[A-Z0-9_]+)(\.\w+)?\s*:(.*)$", line.rstrip("\n"))
        if m and not m.group(2):
            order.append(m.group(1)); texts[m.group(1)] = m.group(3)
    return order, texts

order, en = lang("english")
_, cs = lang("czech")
pos = {k: i for i, k in enumerate(order)}

def clean(t):
    if t is None: return None
    t = re.sub(r"\{P[^}]*\}", lambda m: "", t)
    t = t.replace("{NBSP}", "\u00a0").replace("{NNBSP}", "\u202f").replace("{}", " ").replace("{{", "{")
    t = re.sub(r"\{(BLACK|WHITE|ORANGE|YELLOW|LTBLUE|RED|GREEN|SILVER|GOLD|NUM|[A-Z_ ]*COLOUR)\}", "", t)
    return t.strip()

def title(t):
    t = clean(t)
    if t is None: return None
    t = re.sub(r"\s*:?\s*\{(\d+:)?(STRING\d?|COMMA|NUM|RAW_STRING|CURRENCY_LONG)[^}]*\}\s*$", "", t)
    return re.sub(r"\s*\{[^}]*\}", "", t).rstrip(" :").strip()

def value(t):
    t = clean(t)
    if t is None: return None
    t = re.sub(r"\{(\d+:)?(COMMA|NUM|ZEROFILL_NUM|CURRENCY_LONG|DECIMAL|UNITS_[A-Z_]+|VELOCITY)\d?\}", "%", t)
    return t

settings = {}
for f in sorted(glob.glob(f"{src}/src/table/settings/*.ini")):
    base = f.split("/")[-1][:-4]
    if base in ("old_gameopt_settings", "win32_settings", "window_settings", "company_settings", "currency_settings"): continue
    defaults, cur, sec = {}, None, None
    for line in open(f, encoding="utf-8"):
        line = line.rstrip("\n")
        m = re.match(r"^\[([\w-]+)\]", line)
        if m:
            sec = m.group(1)
            if cur and cur.get("var"): settings[cur["var"]] = cur
            cur = None
            if sec.startswith("SD"): cur = {**defaults, "_t": sec, "_f": base}
            continue
        m = re.match(r"^(\w+)\s*=\s*(.*)$", line)
        if not m: continue
        if sec == "defaults": defaults[m.group(1)] = m.group(2)
        elif cur is not None: cur[m.group(1)] = m.group(2)
    if cur and cur.get("var"): settings[cur["var"]] = cur

# Groups, from the in-game settings tree.
tree = open(f"{src}/src/settingentry_gui.cpp", encoding="utf-8").read()
tree = tree[tree.index("SettingsContainer &GetSettingsTree()"):]
group, pages = {}, {}
for line in tree.splitlines():
    m = re.search(r"SettingsPage \*(\w+) = (\w+)->Add\(new SettingsPage\((\w+)\)", line)
    if m:
        v, parent, s = m.groups()
        pages[v] = (pages.get(parent, []) if parent != "main" else []) + [s]
        continue
    m = re.search(r'(\w+)->Add\(new SettingEntry\("([^"]+)"', line)
    if m: group[m.group(2)] = pages[m.group(1)]
    if line.startswith("\tmain->Init") or "return *main" in line: break

limits = {}
for line in open(dump, encoding="utf-8", errors="replace"):
    m = re.search(r"Current value for '([^']+)' is '(.*)' \(min: (?:\(0\) )?(-?\d+), max: (-?\d+), def: (-?\d+)\)", line)
    if m: limits[m.group(1)] = tuple(int(x) for x in m.groups()[2:])

HIDDEN = {"network.rcon_password", "network.admin_password", "network.client_secret_key", "network.client_public_key",
          "network.server_invite_code", "network.server_invite_code_secret", "network.last_joined", "network.connect_to_ip"}
CLIENT = ("gui.zoom", "gui.sprite_zoom", "sound.", "music.", "news_display.", "misc.", "window.")

res = []
for name, s in settings.items():
    if name in HIDDEN or "." not in name: continue
    flags = set(re.findall(r"SettingFlag::(\w+)", s.get("flags", "")))
    t = s["_t"]
    typ = "bool" if "BOOL" in t else "string" if "SSTR" in t else "list" if "LIST" in t else "int"
    if typ == "list": continue
    if typ != "string" and name not in limits: continue
    e = collections.OrderedDict(name=name, type=typ)
    if name in limits: e["min"], e["max"], e["def"] = limits[name]
    if "OMANY" in t:
        table = None
        text = "".join(open(x, encoding="utf-8").read() for x in sorted(glob.glob(f"{src}/src/table/settings/*.ini")))
        m = re.search(re.escape(s.get("full", "?")) + r"\{([^}]*)\}", text)
        if m: table = re.findall(r'"([^"]*)"', m.group(1))
        e["type"] = "enum"
        if table: e["names"] = table[: limits[name][1] + 1]
    if s.get("str", "STR_NULL") != "STR_NULL" and s["str"] in en:
        e["en"], e["cs"] = title(en[s["str"]]), title(cs.get(s["str"], en[s["str"]]))
    h = s.get("strhelp")
    if h in en and "NO_EXPLANATION" not in h:
        e["helpEn"], e["helpCs"] = clean(en[h]), clean(cs.get(h, en[h]))
    sv = s.get("strval", "STR_NULL")
    if typ == "int" and sv in pos and s.get("val_cb", "nullptr") == "nullptr":
        if ("GuiDropdown" in flags or name in ("difficulty.number_towns", "difficulty.quantity_sea_lakes")) and 0 < e["max"] - e["min"] <= 40:
            keys = [order[pos[sv] + i] for i in range(e["max"] - e["min"] + 1)]
            e["options"] = [[e["min"] + i, value(en[k]), value(cs.get(k, en[k]))] for i, k in enumerate(keys)]
        elif "GuiDropdown" not in flags:
            if value(en[sv]) not in ("", "%"): e["unitEn"], e["unitCs"] = value(en[sv]), value(cs.get(sv, en[sv]))
            if "GuiZeroIsSpecial" in flags:
                k = order[pos[sv] + 1]
                e["zeroEn"], e["zeroCs"] = value(en[k]), value(cs.get(k, en[k]))
    if "Currency" in "".join(flags) or "GuiCurrency" in flags: e["currency"] = True
    if name.startswith("network."): g = ["NETWORK"]
    else: g = group.get(name)
    if g and g != ["NETWORK"]:
        e["group"] = g[0]
        if len(g) > 1: e["sub"] = g[1]
    elif g: e["group"] = "NETWORK"
    elif name.startswith("pf."): e["group"] = "PATHFINDER"
    elif re.search(r"autosave|threaded_saves|date_format", name): e["group"] = "SAVING"
    elif name.startswith("game_creation.") or name in ("difficulty.number_towns", "difficulty.quantity_sea_lakes"): e["group"] = "STR_CONFIG_SETTING_GENWORLD"
    elif re.search(r"_64k_frames|_frame_burst", name): e["group"] = "LIMITS"
    else: e["group"] = "OTHER"
    if "NoNetwork" in flags: e["locked"] = True
    if "NewgameOnly" in flags: e["newgame"] = True
    if name.startswith(CLIENT) : e["client"] = True
    e["scope"] = "server" if t.startswith("SDTC") else "game"
    if name.startswith("game_creation.") and name != "game_creation.ending_year": e["newgame"] = True
    e["level"] = {"SC_BASIC": 0, "SC_ADVANCED": 1}.get(s.get("cat", "SC_ADVANCED"), 2)
    res.append(e)

extra = json.load(open(os.path.join(os.path.dirname(__file__), "settings_extra.json"), encoding="utf-8"))
for e in res:
    for lang_key, text in zip(("en", "cs", "helpEn", "helpCs"), extra["settings"].get(e["name"], [])):
        e[lang_key] = text

for e in res:
    if e["name"] in ("game_creation.map_x", "game_creation.map_y"):
        e["options"] = [[i, str(1 << i), str(1 << i)] for i in range(e["min"], e["max"] + 1)]
    if e["type"] == "enum" and not e.get("names"):
        sys.exit(f"no values found for {e['name']}")

rank = {n: i for i, n in enumerate(extra["settings"])}
res.sort(key=lambda e: (rank.get(e["name"], 999) if e["group"] in ("NETWORK", "SAVING") else 0))

groups = dict(extra["groups"])
for e in res:
    for k in (e["group"], e.get("sub")):
        if k and k in en: groups[k] = [title(en[k]), title(cs.get(k, en[k]))]
json.dump({"groups": groups, "settings": res}, open(out, "w", encoding="utf-8"), ensure_ascii=False, separators=(",", ":"))
print(len(res), "settings,", len(groups), "groups,", sum("options" in e for e in res), "with labelled options")
