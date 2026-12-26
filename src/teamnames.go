package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The rule about names that look like the team of the server. The tags themselves are always taken
// from players without the role, see badges.go. This is about "Admin", "(M0derator) Bob" and the like.

const teamNames = "team_names"

// commonTeamWords is what the administrator starts with. Many of the odd forms would be found by
// themselves, the list shows what is meant.
const commonTeamWords = "[admin], (admin), {admin}, <admin>, «admin», \"admin\", 'admin', „admin“, |admin|, *admin*, -admin-, _admin_, =admin=, ~admin~, " +
	"[mod], (mod), {mod}, <mod>, «mod», \"mod\", 'mod', |mod|, -mod-, _mod_, [vip], (vip), {vip}, <vip>, «vip», \"vip\", 'vip', |vip|, -vip-, _vip_, " +
	"admin*, adm, 4dmin*, @dmin*, adm1n*, 4dm1n*, @dm1n*, admln*, admlin*, addmin*, adnin*, aadmin*, administrator*, superadmin*, headadmin*, mainadmin*, serveradmin*, theadmin*, realadmin*, coadmin*, " +
	"mod, mods, m0d, moderator*, m0derator*, moderat*, supermod, headmod, vip, v1p, vlp, " +
	"owner, 0wner, coowner, server, s3rver, serverteam, staff, st4ff, support, supp0rt, operator, 0perator, sysop, sysadmin*, webmaster, gamemaster, gm, host, hoster, root, r00t, console, rcon, system, " +
	"spravce, spravca, majitel, vlastnik, vedeni, sef, boss"

// lookAlike are signs that people write in place of letters, also the Cyrillic ones that look the same.
var lookAlike = map[rune]rune{'0': 'o', '1': 'i', '!': 'i', '|': 'i', '3': 'e', '4': 'a', '@': 'a', '5': 's', '$': 's', '7': 't',
	'а': 'a', 'е': 'e', 'о': 'o', 'р': 'p', 'с': 'c', 'х': 'x', 'у': 'y', 'і': 'i', 'м': 'm', 'т': 't', 'к': 'k', 'в': 'b', 'н': 'h'}

const wrapping = " []{}()<>«»‹›\"'„“”‚‘’`´|-_=~+.:;/\\#^°·"

func foldLetter(c rune, swap bool) rune {
	if swap {
		if x, ok := lookAlike[unicode.ToLower(c)]; ok {
			return x
		}
	}
	for _, x := range withoutAccents.Replace(string(unicode.ToLower(c))) {
		return x
	}
	return c
}

func foldName(s string) string {
	return strings.Map(func(c rune) rune { return foldLetter(c, true) }, strings.Join(strings.Fields(s), " "))
}

// teamWord tells whether a word of a name is one of the forbidden ones.
func teamWord(word string, words []string) bool {
	for _, w := range words {
		start, any := strings.CutSuffix(w, "*")
		if start != "" && (word == start || any && strings.HasPrefix(word, start)) {
			return true
		}
	}
	return false
}

// decentName takes forbidden words out of a name. The rest may be empty.
func decentName(name, words string, tags []string) (string, bool) {
	var list []string
	for _, w := range strings.Split(words, ",") {
		// Signs around a word are of no importance, a name is searched without them.
		w = strings.TrimRight(strings.TrimLeft(w, wrapping+"*"), wrapping)
		if w = strings.ReplaceAll(w, "**", "*"); w != "" {
			// digits in a name count as letters, so they must in the word as well
			list = append(list, strings.Map(func(c rune) rune {
				if c == '*' {
					return c
				}
				return foldLetter(c, true)
			}, w))
		}
	}
	for _, tag := range tags { // the word in a tag is forbidden without its brackets, too
		word := strings.TrimFunc(tag, func(c rune) bool { return !unicode.IsLetter(c) })
		if len([]rune(word)) > 1 {
			list = append(list, foldName(word))
		}
	}
	// A d m i n
	letters := strings.FieldsFunc(name, func(c rune) bool { x := foldLetter(c, true); return !unicode.IsLetter(x) })
	if len(letters) > 2 && !slices.ContainsFunc(letters, func(l string) bool { return len([]rune(l)) > 1 }) && teamWord(foldName(strings.Join(letters, "")), list) {
		return "", true
	}
	// A name is looked at twice: with signs that stand for letters and with the same signs as separators.
	runes, found := []rune(name), false
	for _, swap := range []bool{true, false} {
		var out []rune
		for i := 0; i < len(runes); {
			j, word := i, []rune{}
			for ; j < len(runes); j++ {
				c := foldLetter(runes[j], swap)
				if !unicode.IsLetter(c) && !(!swap && unicode.IsDigit(c)) {
					break
				}
				word = append(word, c)
			}
			if j == i {
				out = append(out, runes[i])
				i++
				continue
			}
			if teamWord(string(word), list) {
				found = true
			} else {
				out = append(out, runes[i:j]...)
			}
			i = j
		}
		runes = out
	}
	if !found {
		return name, false
	}
	rest := strings.NewReplacer("[]", "", "()", "", "{}", "", "<>", "", "«»", "").Replace(string(runes))
	rest = strings.TrimFunc(strings.Join(strings.Fields(rest), " "), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
	if !strings.ContainsFunc(rest, unicode.IsLetter) {
		rest = ""
	}
	return rest, true
}

// staffNames are the names of players with a role by their folded form.
func (s *store) staffNames() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT name FROM players WHERE role<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		if n = cleanText(n); len([]rune(n)) > 2 && !standardName.MatchString(n) {
			out[foldName(n)] = true
		}
	}
	return out, rows.Err()
}

// allowedName is the name a player without a role may have, the same one when it is fine.
func (r *rules) allowedName(c Client, all []Client, staff map[string]bool) string {
	name, bad := decentName(c.Name, r.current().Rules[teamNames].Words, r.srv.badges.words())
	if !bad && !staff[foldName(c.Name)] {
		return c.Name
	}
	if name == "" || staff[foldName(name)] {
		return fmt.Sprintf("Guest %d", c.ID)
	}
	for _, o := range all {
		if o.ID != c.ID && strings.EqualFold(o.Name, name) { // the game would refuse it
			return fmt.Sprintf("%s %d", name, c.ID)
		}
	}
	return name
}

// keepNames is asked by the loop that puts the tags in front of names.
func (r *rules) keepNames(all []Client) func(Client) string {
	same := func(c Client) string { return c.Name }
	if !r.current().on(teamNames) {
		return same
	}
	staff, err := r.srv.db.staffNames()
	if err != nil {
		log.Printf("rules: %v", err)
		return same
	}
	return func(c Client) string {
		if c.Web || r.srv.roleOf(c.Key) != "" {
			return c.Name
		}
		return r.allowedName(c, all, staff)
	}
}

// nameOffence counts a forbidden name. It is one too many when over is true, and the player leaves.
func (r *rules) nameOffence(ctx context.Context, c Client, name string) (over bool) {
	g, now := r.current(), time.Now()
	en, cs := "Your name looks like the team of this server.", "Tvoje jméno vypadá jako jméno správce serveru."
	allowed := g.warnsBefore(teamNames)
	r.chatMu.Lock()
	count, over := r.count(g, c, teamNames, now)
	r.chatMu.Unlock()
	if over {
		r.punish(ctx, c, teamNames, en+" Choose another one.", cs+" Zvol si jiné.")
		return true
	}
	of := fmt.Sprintf("%d/%d", count, allowed)
	en, cs = en+" It was changed to "+name+".", cs+" Server ho změnil na "+name+"."
	if count == allowed {
		en, cs = en+" Next time the server disconnects you.", cs+" Příště tě server odpojí."
	}
	r.tell(c.ID, en+" Warning "+of+".", cs+" Upozornění "+of+".")
	r.note("rule_name", "%s → %s", cleanText(c.raw), name)
	r.srv.history.add("rule_warned", c, teamNames+" "+of)
	return false
}
