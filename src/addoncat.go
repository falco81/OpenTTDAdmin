package main

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// Categories of add-ons other than mods. The catalogue has only loose tags for scripts, so their descriptions are read too.

// knownAddons are popular ones, shown first.
var knownAddons = map[string][]string{
	"ai": strings.Fields(`HOGE ADML NONO NCAB LDAF CIVL SMPL TRAI CHOO OTVI RRUN SHIP DCTR Rwai TESH AIAI`),
	"gs": strings.Fields(`SIVY REVI CAGO SMCB BBEE VIsV CBGS LeTa BREF CSUB NGBR PRDB SyCG`),
}

var vehicleWords = []struct {
	kind string
	form *regexp.Regexp
}{
	{"trains", regexp.MustCompile(`(?i)\b(trains?|rail\w*|monorail|maglev)\b`)},
	{"road", regexp.MustCompile(`(?i)\b(road ?vehicles?|bus(es)?|trucks?|trams?|lorr(y|ies)|rvs?|road)\b`)},
	{"aircraft", regexp.MustCompile(`(?i)\b(air(craft|planes?|lines?|ports?|)|planes?|helicopters?|fl(y|ies|ying|ights?))\b`)},
	{"ships", regexp.MustCompile(`(?i)\b(ships?|ferr(y|ies)|boats?)\b`)},
}

var scriptWords = []struct {
	kind string
	form *regexp.Regexp
}{
	{"goals", regexp.MustCompile(`(?i)\b(goals?|challenges?|competiti\w+|win(ner|s)?|awards?|compan(y|ies) values?|league)\b`)},
	{"growth", regexp.MustCompile(`(?i)\b(towns?|cit(y|ies)|villages?|growth|population)\b`)},
	{"economy", regexp.MustCompile(`(?i)\b(industr\w+|cargos?|subsid\w+|money|cash|production|economy|tolls?)\b`)},
}

// mapWords are tags of maps that are not regions.
var mapWords = strings.Fields(`square rectangle narrow tiny small normal large huge low high very-low very-high very-flat flat hilly mountainous
	temperate sub-arctic arctic sub-tropical tropical toyland`)

func (c *catalogueItem) sortAddon() {
	c.Regions = []string{}
	c.Kind, c.Does = sorted(c.Type, c.Name, c.Text, c.Tags)
	if isMap(c.Type) {
		for _, t := range c.Tags {
			if !slices.Contains(mapWords, t) {
				c.Regions = append(c.Regions, t)
			}
		}
	}
	c.rank = slices.IndexFunc(knownAddons[c.Type], func(k string) bool { return strings.EqualFold(hexText(k), c.ID) })
	if c.rank < 0 {
		c.rank = 1000
	}
}

func hexText(s string) string {
	const h = "0123456789ABCDEF"
	out := []byte{}
	for i := range len(s) {
		out = append(out, h[s[i]>>4], h[s[i]&15])
	}
	return string(out)
}

func sorted(kind, name, text string, tags []string) (string, []string) {
	all := strings.Join(tags, " ") + "\n" + name + "\n" + text
	switch kind {
	case "ai":
		does := []string{}
		for _, w := range vehicleWords {
			if w.form.MatchString(all) {
				does = append(does, w.kind)
			}
		}
		switch len(does) {
		case 0:
			return "other", does
		case 1:
			return does[0], does
		}
		return "mixed", does
	case "gs":
		for _, text := range []string{strings.Join(tags, " ") + " " + name, text} { // what the author stresses comes first
			for _, w := range scriptWords {
				if w.form.MatchString(text) {
					return w.kind, nil
				}
			}
		}
	case "scenario", "heightmap":
		for tag, k := range map[string]string{"temperate": "temperate", "sub-arctic": "arctic", "sub-tropical": "tropic", "toyland": "toyland"} {
			if slices.Contains(tags, tag) {
				return k, nil
			}
		}
		for _, k := range []string{"very-flat", "flat", "hilly", "mountainous"} {
			if kind == "heightmap" && slices.Contains(tags, k) {
				return strings.TrimPrefix(k, "very-"), nil
			}
		}
	}
	return "other", nil
}

func sortAddon(f *addonFile) { f.Kind, f.Does = sorted(f.Type, f.Name, f.Text, f.Tags) }

// useNew switches on scripts that were just downloaded.
func (a *addonStore) useNew(ctx context.Context, items []*catalogueItem, use modUse) error {
	if !use.New && !use.Run || use.Replace {
		return nil // an update keeps its place in the list, because scripts are used by their names
	}
	files, err := a.files(ctx)
	if err != nil {
		return err
	}
	for _, c := range items {
		i := slices.IndexFunc(files, func(f *addonFile) bool { return f.key() == c.key() && f.Script != nil })
		if i < 0 {
			if isMap(c.Type) {
				continue
			}
			return detailError{"addon_silent", c.Name}
		}
		s := usedScript{Name: files[i].Script.Name}
		if use.New {
			n := a.next()
			if c.Type == "gs" {
				n.GS = &s
			} else if !n.uses("ai", s.Name) {
				n.AI = append(n.AI, s)
			}
			if err := a.setNext(ctx, *n); err != nil {
				return err
			}
		}
		if use.Run && c.Type == "ai" {
			if _, err := a.startAI(ctx, s); err != nil {
				return err
			}
		}
		if use.Run && c.Type == "gs" {
			if err := a.useScript(ctx, &s); err != nil {
				return err
			}
		}
	}
	return nil
}
