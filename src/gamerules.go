package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Rules of the server. Some are only words, others are watched and carried out by the server, see
// gamerulesrun.go. All that are switched on make up the text {rules} for messages to players.

const (
	rulesOption  = "game_rules"
	ruleAuthor   = ":rule" // of companies opened by a rule, no administrator can have this name
	rulesName    = "[rules]"
	maxOwnRules  = 30
	maxRuleText  = 200
	standardMax  = 15 // companies in a game
	secondsInDay = 24 * 3600
)

// ruleDef is a rule the server knows. The sentences are what players read, {n} is the number.
type ruleDef struct {
	Key     string                                `json:"key"`
	Group   string                                `json:"group"`
	Number  []int64                               `json:"limits,omitempty"` // default, minimum, maximum
	Unit    string                                `json:"unit,omitempty"`
	Words   bool                                  `json:"takes_words,omitempty"`
	Danger  bool                                  `json:"danger,omitempty"`     // it deletes companies
	Warns   bool                                  `json:"warns,omitempty"`      // warnings come first
	Windows bool                                  `json:"windows,omitempty"`    // it counts within some minutes
	Bans    bool                                  `json:"bans,omitempty"`       // it bans players
	Script  bool                                  `json:"script,omitempty"`     // it needs editing switched on
	Quiet   bool                                  `json:"quiet,omitempty"`      // players are not told about it in the rules
	Options []option                              `json:"optionDefs,omitempty"` // more numbers
	say     func(r ruleState, lang string) string // instead of the sentences below
	english string
	czech   string
}

// option is one more number of a rule.
type option struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"` // number, choice, clock (minutes of the day) or weekday (0 is Sunday)
	Unit    string   `json:"unit,omitempty"`
	Limits  [3]int64 `json:"limits"` // default, minimum, maximum
	Choices []string `json:"choices,omitempty"`
}

func numberOption(key, unit string, standard, least, most int64) option {
	return option{Key: key, Kind: "number", Unit: unit, Limits: [3]int64{standard, least, most}}
}

func choice(key string, list ...string) option {
	return option{Key: key, Kind: "choice", Limits: [3]int64{0, 0, int64(len(list) - 1)}, Choices: list}
}

var ruleDefs = []ruleDef{
	{Key: "fair", Group: "words", english: "Be polite and play fair.", czech: "Chovej se slušně a hraj férově."},
	{Key: "no_block", Group: "words", english: "Do not block tracks, roads or stations of others.", czech: "Neblokuj ostatním koleje, silnice ani stanice."},
	{Key: "no_harm", Group: "words", english: "Do not cause crashes and do not flood the land of others.", czech: "Nezpůsobuj nehody a nezaplavuj ostatním území."},
	{Key: "no_land", Group: "words", english: "Do not buy land or build tracks only to be in the way.", czech: "Nekupuj pozemky a nestav koleje jen proto, abys překážel."},
	{Key: "no_steal", Group: "words", english: "Do not serve industries that somebody else already serves without asking.", czech: "Neobsluhuj bez domluvy průmysl, který už obsluhuje někdo jiný."},
	{Key: "towns", Group: "words", english: "Leave room in towns for the stations of others.", czech: "Nech ve městech místo i pro stanice ostatních."},
	{Key: "tidy", Group: "words", english: "Remove tracks and stations that you no longer use.", czech: "Ukliď koleje a stanice, které už nepoužíváš."},
	{Key: "terrain", Group: "words", english: "Do not reshape the landscape more than you need.", czech: "Neupravuj krajinu víc, než potřebuješ."},
	{Key: "accounts", Group: "words", english: "Do not help yourself with a second player of your own.", czech: "Nepomáhej si druhým vlastním hráčem."},
	{Key: "newcomers", Group: "words", english: "Help new players and leave them some room.", czech: "Pomáhej nováčkům a nech jim trochu místa."},

	{Key: "away_open", Group: "away", Number: []int64{7, 1, 365}, Unit: "days", english: "If the owner of a company does not play for {n}, the company opens to everyone. If the owner comes back in time, it is locked again.",
		czech: "Když majitel firmy nehraje {n}, firma se otevře všem. Když se včas vrátí, zase se zamkne."},
	{Key: "away_claim", Group: "away", english: "The first player without a company of their own who joins such an open company becomes its owner.",
		czech: "Kdo nemá vlastní firmu a první do takové otevřené firmy vstoupí, stane se jejím majitelem."},
	{Key: "full_open", Group: "away", Number: []int64{2, 1, 365}, Unit: "days", english: "When there is no place for another company, the one whose owner has been away the longest opens, after {n} at the earliest.",
		czech: "Když už není místo pro další firmu, otevře se ta, jejíž majitel nehraje nejdéle, nejdřív ale po {n:for}."},
	{Key: "away_delete", Group: "away", Number: []int64{30, 1, 365}, Unit: "days", Danger: true, english: "If the owner of a company does not play for {n}, the company is deleted.",
		czech: "Když majitel firmy nehraje {n}, firma se smaže."},
	{Key: "empty_delete", Group: "away", Number: []int64{24, 1, 720}, Unit: "hours", Danger: true, english: "A company without vehicles is deleted when nobody plays it for {n}.",
		czech: "Firma bez vozidel se smaže, když ji nikdo nehraje {n}."},
	{Key: "protect_rich", Group: "away", Number: []int64{10000000, 1, 1e15}, Unit: "money", english: "Companies worth {n} or more are never deleted for this.",
		czech: "Firmy s hodnotou od {n} se kvůli tomu nikdy nemažou."},

	{Key: "owner_notice", Group: "away", Quiet: true, Number: []int64{3, 1, 60}, Unit: "days", english: "An owner who comes back hears that the company had less than {n} left before it opens or is deleted.",
		czech: "Majitel se po návratu dozví, že firmě zbývalo méně než {n} do otevření nebo smazání."},

	{Key: "one_company", Group: "players", Number: []int64{1, 1, 15}, Unit: "count", Danger: true, english: "Companies per player: {n} at most.", czech: "Firem na jednoho hráče: nejvýš {n}."},
	{Key: "start_bonus", Group: "players", Number: []int64{100000, 1000, 1000000000}, Unit: "money", Script: true, english: "Everyone gets {n} for their first company in this game.",
		czech: "Každý dostane na svou první firmu v téhle hře {n}."},
	{Key: "real_name", Group: "players", Number: []int64{5, 1, 60}, Unit: "minutes", english: "Choose a name of your own. Who is called just Player is disconnected after {n}.",
		czech: "Zvol si vlastní jméno. Kdo se jmenuje jen Player, toho server po {n:for} odpojí."},
	{Key: teamNames, Group: "players", Warns: true, Number: []int64{2, 0, 10}, Unit: "count", Words: true, english: "Do not pretend to be an administrator of the server. The server changes such names and disconnects who does not stop.",
		czech: "Nevydávej se za správce serveru. Taková jména server změní a kdo nepřestane, toho odpojí."},
	{Key: nameChanges, Group: "players", Warns: true, Windows: true, Number: []int64{3, 1, 50}, Unit: "count", english: "Do not change your name all the time. More than {n}× in {window} brings a warning and then a disconnection.",
		czech: "Neměň si jméno pořád dokola. Víc než {n}× za {window} znamená upozornění a pak odpojení."},
	{Key: "spectators", Group: "players", Number: []int64{60, 5, 1440}, Unit: "minutes", english: "Who only watches is disconnected after {n}.",
		czech: "Kdo jen přihlíží, toho server po {n:for} odpojí."},

	{Key: "reserved", Group: "players", Number: []int64{1, 1, 50}, Unit: "count", Options: []option{numberOption("hours", "hours", 10, 1, 1000)},
		english: "Places kept for regular players: {n}. Regular is who has a company or has played here for {hours}.",
		czech:   "Míst vyhrazených pro stálé hráče: {n}. Stálý hráč je ten, kdo tu má firmu nebo tu odehrál {hours}."},
	{Key: "admin_preview", Group: "players", Quiet: true, english: "Administrators in the live game on the web see welcomes and warnings like players, but are never disconnected.",
		czech: "Správci v živé hře na webu vidí uvítání a upozornění jako hráči, ale server je nikdy neodpojí."},

	{Key: "private_commands", Group: "chat", english: "Write commands with a password only to the server: press Ctrl+Shift+Enter.",
		czech: "Příkazy s heslem piš jen serveru: stiskni Ctrl+Shift+Enter."},
	{Key: "bad_words", Group: "chat", Warns: true, Number: []int64{2, 0, 10}, Unit: "count", Words: true, english: "No rude words in the chat. The server disconnects who does not stop.",
		czech: "V chatu žádná sprostá slova. Kdo nepřestane, toho server odpojí."},
	{Key: "flood", Group: "chat", Warns: true, Number: []int64{6, 3, 50}, Unit: "count", english: "Do not flood the chat. The server disconnects who does not stop.",
		czech: "Nezahlcuj chat. Kdo nepřestane, toho server odpojí."},
	{Key: "auto_ban", Group: "chat", Bans: true, Number: []int64{3, 1, 20}, Unit: "count", english: "Who gets disconnected for {for} {n}× within {within} is banned {ban}.",
		czech: "Koho server odpojí za {for} {n}× za {within}, dostane ban {ban}."},

	{Key: "vote_kick", Group: "votes", Number: []int64{60, 51, 100}, Unit: "percent",
		Options: []option{numberOption("voters", "count", 3, leastToKick, 50), numberOption("stay", "minutes", 10, 0, 1440), numberOption("time", "seconds", 60, 20, 300), numberOption("away", "minutes", 15, 0, 1440),
			numberOption("wait", "minutes", 15, 1, 1440), numberOption("spare", "minutes", 60, 0, 1440)},
		english: "Players can vote somebody out: !votekick NAME, then !yes or !no. It takes {n} of the players and at least 3 voices.",
		czech:   "Hráči můžou někoho vyhodit hlasováním: !votekick JMÉNO, pak !ano nebo !ne. Je potřeba {n} hráčů a nejméně 3 hlasy."},
	{Key: "vote_pause", Group: "votes", Number: []int64{60, 50, 100}, Unit: "percent",
		Options: []option{numberOption("voters", "count", 2, 1, 50), numberOption("time", "seconds", 60, 20, 300), numberOption("length", "minutes", 10, 1, 120), numberOption("wait", "minutes", 5, 0, 120)},
		english: "Players can vote for a pause of at most {length}: !votepause, then !yes or !no. It takes {n} of the players.",
		czech:   "Hráči můžou hlasovat o pauze, nejvýš na {length}: !votepause, pak !ano nebo !ne. Je potřeba {n} hráčů."},

	{Key: contestRule, Group: "events", Script: true, Options: []option{choice("what", contestKinds...), choice("every", "week", "day", "month"), {Key: "day", Kind: "weekday", Limits: [3]int64{0, 0, 6}}, {Key: "clock", Kind: "clock", Limits: [3]int64{20 * 60, 0, 24*60 - 1}},
		numberOption("companies", "count", 2, 1, 15), numberOption("prize", "money", 0, 0, 1e12)}, say: contestSentence},
	{Key: mapRule, Group: "events", Danger: true, Options: []option{numberOption("year", "count", 2050, 0, 5000000), numberOption("years", "years", 0, 0, 100000), numberOption("days", "days", 0, 0, 3650), numberOption("value", "money", 0, 0, 1e15), numberOption("notice", "minutes", 10, 1, 120)}, say: mapSentence},
}

// commonRudeWords is what the administrator starts with. Accents do not matter. Endings are left open
// only where no decent word begins the same way, such as the German Kurve or the name Kundera.
const commonRudeWords = "kurva, kurvo, kurvy, kurvu, zkurv*, vykurv*, pica, pico, pici, picus*, curak*, kokot*, zmrd*, mrdk*, mrdat, " +
	"debil*, idiot*, kreten*, hajzl*, buzerant*, buzna, buzny, kunda, kundo, kundy, jebat*, zjeb*, vyjeb*, srack*, chcipni*, negr, negri, cigos*, " +
	"fuck*, motherfuck*, fck, shit*, bullshit*, bitch*, cunt*, asshole*, bastard*, dickhead*, whore*, slut*, faggot*, nigger*, nigga*, retard, retards, retarded, wanker*, twat*, stfu, kys, " +
	"kurw*, chuj*, pierdol*, spierdal*, jebac*, arschloch*, hurensohn*, scheiss*, fotze*"

var withoutAccents = strings.NewReplacer("á", "a", "ä", "a", "č", "c", "ć", "c", "ď", "d", "é", "e", "ě", "e", "ę", "e", "ą", "a", "í", "i", "ĺ", "l", "ľ", "l", "ł", "l", "ň", "n", "ń", "n",
	"ó", "o", "ô", "o", "ö", "o", "ř", "r", "ŕ", "r", "š", "s", "ś", "s", "ß", "ss", "ť", "t", "ú", "u", "ů", "u", "ü", "u", "ý", "y", "ž", "z", "ź", "z", "ż", "z")

func (d *ruleDef) words() string {
	if d.Key == teamNames {
		return commonTeamWords
	}
	return commonRudeWords
}

func ruleDefOf(key string) *ruleDef {
	for i := range ruleDefs {
		if ruleDefs[i].Key == key {
			return &ruleDefs[i]
		}
	}
	return nil
}

type ruleState struct {
	On      bool             `json:"on"`
	Number  int64            `json:"number"`
	Words   string           `json:"words,omitempty"`
	Text    string           `json:"text,omitempty"`   // instead of the standard sentence
	Save    string           `json:"save,omitempty"`   // name of the save before a new map
	Server  string           `json:"server,omitempty"` // name of the server with {restart}
	From    string           `json:"from,omitempty"`   // the save a map starts from, a random map when empty
	Options map[string]int64 `json:"options,omitempty"`
	Window  int64            `json:"window,omitempty"` // minutes in which changes of a name count together
	Forget  int64            `json:"forget,omitempty"` // minutes after which warnings no longer count, -1 for never
	Within  int64            `json:"within,omitempty"` // days in which disconnections count together
	Length  int64            `json:"length,omitempty"` // days of a ban, -1 for good
	Counts  []string         `json:"counts"`           // rules whose disconnections lead to a ban
}

type ownRule struct {
	On   bool   `json:"on"`
	Text string `json:"text"`
}

const forgetMinutes = 60

// warnings of one player for one rule.
type warnings struct {
	Rule  string    `json:"rule"`
	Who   string    `json:"who"` // public key, or the address of somebody without one
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

// over tells whether the warnings no longer count.
func (w *warnings) over(now time.Time, forget int64) bool {
	return forget > 0 && now.Sub(w.Last) >= time.Duration(forget)*time.Minute
}

// add counts another offence and tells whether it is one too many. Offences that came long after
// the previous one start from the beginning.
func (w *warnings) add(now time.Time, allowed int, forget int64) bool {
	if w.over(now, forget) {
		w.Count = 0
	}
	w.Count, w.Last = w.Count+1, now
	return w.Count > allowed
}

type gameRules struct {
	Lang  string               `json:"lang"` // en, cs or both
	Rules map[string]ruleState `json:"rules"`
	Own   []ownRule            `json:"own"`
}

func parseRules(text string) (*gameRules, error) {
	g := &gameRules{Lang: "en"}
	if text != "" {
		if err := json.Unmarshal([]byte(text), g); err != nil {
			return nil, err
		}
	}
	all := map[string]ruleState{}
	for _, d := range ruleDefs {
		r, ok := g.Rules[d.Key]
		if !ok && d.Number != nil {
			r.Number = d.Number[0]
		}
		if d.Key == "vote_kick" {
			r.Number = max(r.Number, d.Number[1]) // an older version allowed less
		}
		if d.Words && strings.Trim(r.Words, " ,*") == "" {
			r.Words = d.words()
		}
		if d.Windows && r.Window == 0 {
			r.Window = changesMinutes
		}
		if d.Warns && r.Forget == 0 {
			r.Forget = forgetMinutes
		}
		for _, o := range d.Options {
			if v, ok := r.Options[o.Key]; !ok {
				r.Options = withOption(r.Options, o.Key, o.Limits[0])
			} else if o.Kind == "number" && v < o.Limits[1] { // an older version allowed less
				r.Options = withOption(r.Options, o.Key, o.Limits[1])
			}
		}
		if d.Bans && r.Counts == nil {
			r.Counts = []string{"bad_words", "flood"}
		}
		if d.Bans && r.Within == 0 {
			r.Within = withinDays
		}
		if d.Bans && r.Length == 0 {
			r.Length = banDays
		}
		all[d.Key] = r
	}
	g.Rules = all
	if g.Own == nil {
		g.Own = []ownRule{}
	}
	return g, nil
}

func (g *gameRules) on(key string) bool           { return g.Rules[key].On }
func (g *gameRules) opt(key, option string) int64 { return g.Rules[key].Options[option] }
func (g *gameRules) num(key string) int64         { return g.Rules[key].Number }

// withOption leaves the map of an older set of rules as it is.
func withOption(m map[string]int64, key string, v int64) map[string]int64 {
	n := map[string]int64{key: v}
	for k, x := range m {
		if k != key {
			n[k] = x
		}
	}
	return n
}

// check cleans what came from the browser.
func (g *gameRules) check() error {
	if !slices.Contains([]string{"en", "cs", "both"}, g.Lang) || len(g.Own) > maxOwnRules {
		return codeError("bad_value")
	}
	for _, d := range ruleDefs {
		r := g.Rules[d.Key]
		if d.Number == nil {
			r.Number = 0
		} else if r.Number < d.Number[1] || r.Number > d.Number[2] {
			return codeError("msg_number")
		}
		var more map[string]int64
		for _, o := range d.Options {
			v, ok := r.Options[o.Key]
			if !ok {
				v = o.Limits[0]
			}
			if v < o.Limits[1] || v > o.Limits[2] {
				return codeError("msg_number")
			}
			more = withOption(more, o.Key, v)
		}
		r.Options = more
		if d.Key != mapRule {
			r.Save, r.From, r.Server = "", "", ""
		} else if !validMapSave(r.Save) || r.From != "" && !saveName.MatchString(r.From) && !mapSource.MatchString(r.From) {
			return codeError("bad_name")
		} else if n := (&gameRules{Lang: g.Lang, Rules: map[string]ruleState{mapRule: r}}).serverName(); len(n) > longestServerName || strings.ContainsAny(n, "\"\\\r\n\x00") {
			return codeError("bad_server_name")
		}
		if !d.Bans {
			r.Within, r.Length, r.Counts = 0, 0, nil
		} else {
			if r.Within == 0 {
				r.Within = withinDays
			}
			if r.Length == 0 {
				r.Length = banDays
			}
			if r.Counts == nil {
				r.Counts = []string{"bad_words", "flood"}
			}
			counts := []string{}
			for _, o := range offences {
				if slices.Contains(r.Counts, o.key) {
					counts = append(counts, o.key)
				}
			}
			if r.Counts = counts; len(counts) == 0 {
				return codeError("rules_counts")
			}
			if r.Within < 1 || r.Within > 365 || r.Length < -1 || r.Length > 3650 {
				return codeError("bad_value")
			}
		}
		if !d.Windows {
			r.Window = 0
		} else if r.Window == 0 {
			r.Window = changesMinutes
		} else if r.Window < 1 || r.Window > 24*60 {
			return codeError("bad_value")
		}
		if !d.Warns {
			r.Forget = 0
		} else if r.Forget == 0 {
			r.Forget = forgetMinutes
		} else if r.Forget < -1 || r.Forget > 30*24*60 {
			return codeError("bad_value")
		}
		if r.Text = cleanText(r.Text); utf8.RuneCountInString(r.Text) > maxRuleText {
			return codeError("msg_long")
		}
		if r.Words = cleanText(r.Words); !d.Words {
			r.Words = ""
		} else if strings.Trim(r.Words, " ,*") == "" {
			r.Words = d.words()
		} else if len(r.Words) > 2000 {
			return codeError("rules_words")
		}
		g.Rules[d.Key] = r
	}
	for i := range g.Own {
		if g.Own[i].Text = cleanText(g.Own[i].Text); g.Own[i].Text == "" || utf8.RuneCountInString(g.Own[i].Text) > maxRuleText {
			return codeError("rules_own")
		}
	}
	if g.on("away_open") && g.on("away_delete") && g.num("away_delete") <= g.num("away_open") {
		return codeError("rules_order")
	}
	return nil
}

/* ---- texts for players ---- */

// czechForm picks one of three forms: 1 den, 2 dny, 5 dní.
func czechForm(n int64, one, few, many string) string {
	switch {
	case n == 1:
		return one
	case n >= 2 && n <= 4:
		return few
	}
	return many
}

func amount(n int64, unit, lang string, after bool) string {
	if unit == "money" {
		return pounds(n)
	}
	if unit == "percent" {
		return fmt.Sprintf("%d %%", n)
	}
	t := thousands(strconv.FormatInt(n, 10))
	if lang == "en" {
		if unit == "count" {
			return t
		}
		if n == 1 {
			unit = strings.TrimSuffix(unit, "s")
		}
		return t + " " + unit
	}
	forms := map[string][3]string{"days": {"den", "dny", "dní"}, "hours": {"hodinu", "hodiny", "hodin"}, "minutes": {"minutu", "minuty", "minut"}, "seconds": {"sekundu", "sekundy", "sekund"}}
	if after { // "po ..." needs another case
		forms = map[string][3]string{"days": {"dni", "dnech", "dnech"}, "hours": {"hodině", "hodinách", "hodinách"}, "minutes": {"minutě", "minutách", "minutách"}}
	}
	if f, ok := forms[unit]; ok {
		return t + " " + czechForm(n, f[0], f[1], f[2])
	}
	return t
}

func windowText(minutes int64, lang string) string {
	if minutes >= 60 && minutes%60 == 0 {
		return amount(minutes/60, "hours", lang, false)
	}
	return amount(minutes, "minutes", lang, false)
}

func (d *ruleDef) sentence(r ruleState, lang string) string {
	s := d.english
	if lang == "cs" {
		s = d.czech
	}
	if d.say != nil {
		s = d.say(r, lang)
	}
	if r.Text != "" {
		s = r.Text
	}
	for _, o := range d.Options {
		if o.Kind == "number" {
			s = strings.ReplaceAll(s, "{"+o.Key+"}", amount(r.Options[o.Key], o.Unit, lang, false))
		}
	}
	return strings.NewReplacer("{n}", amount(r.Number, d.Unit, lang, false), "{n:for}", amount(r.Number, d.Unit, lang, true),
		"{window}", windowText(r.Window, lang), "{within}", amount(r.Within, "days", lang, false), "{ban}", banLength(r.Length, lang), "{for}", offenceNames(r.Counts, lang)).Replace(s)
}

// useful tells rules that only mean something together with another one.
func (g *gameRules) useful(key string) bool {
	switch key {
	case "protect_rich":
		return g.on("away_delete") || g.on("empty_delete")
	case banRule:
		return len(g.counted()) > 0
	case "owner_notice":
		return g.on("away_open") || g.on("away_delete") || g.on("empty_delete")
	case mapRule:
		return g.opt(mapRule, "year")+g.opt(mapRule, "years")+g.opt(mapRule, "days")+g.opt(mapRule, "value") > 0
	case "away_claim":
		return g.on("away_open") || g.on("full_open")
	}
	return true
}

func (g *gameRules) lines(lang string) []string {
	out := []string{}
	add := func(s string) {
		if s != "" {
			out = append(out, fmt.Sprintf("%d. %s", len(out)+1, s))
		}
	}
	for _, words := range []bool{true, false} {
		for i := range ruleDefs {
			d := &ruleDefs[i]
			if r := g.Rules[d.Key]; r.On && !d.Quiet && (d.Group == "words") == words && g.useful(d.Key) {
				if d.Bans {
					r.Counts = g.counted()
				}
				add(d.sentence(r, lang))
			}
		}
		if words {
			for _, o := range g.Own {
				if o.On {
					add(o.Text)
				}
			}
		}
	}
	return out
}

// text is the value {rules}.
func (g *gameRules) text() string {
	if g.Lang != "both" {
		return strings.Join(g.lines(g.Lang), "\n")
	}
	cs, en := g.lines("cs"), g.lines("en")
	if len(cs) == 0 {
		return ""
	}
	return strings.Join(cs, "\n") + "\n\n" + strings.Join(en, "\n")
}

/* ---- decisions ---- */

// awayCompany is what the rules about absent owners look at.
type awayCompany struct {
	idle      int64 // seconds without its owner and without anybody inside, while the server ran
	protected bool
	safe      bool // a power of the owner
	busy      bool // the owner or somebody else plays it
	open      bool
	value     int64
	vehicles  int
}

// next says what a rule will do with a company and when.
func (g *gameRules) next(c awayCompany) (rule string, in int64) {
	if c.protected || c.safe || c.busy {
		return "", 0
	}
	try := func(key string, unit int64) {
		if !g.on(key) {
			return
		}
		left := g.num(key)*unit - c.idle
		if rule == "" || left < in {
			rule, in = key, left
		}
	}
	if !c.open {
		try("away_open", secondsInDay)
	}
	if !g.on("protect_rich") || c.value < g.num("protect_rich") {
		try("away_delete", secondsInDay)
		if c.vehicles == 0 {
			try("empty_delete", 3600)
		}
	}
	return rule, max(0, in)
}

// longestAway picks the company to open when there is no place for another one, 0 for none.
func (g *gameRules) longestAway(all map[int]awayCompany, places int) int {
	if !g.on("full_open") || len(all) < places {
		return 0
	}
	best := 0
	for id, c := range all {
		if c.open && !c.protected && !c.safe { // one that waits for a player is enough
			return 0
		}
		if c.protected || c.safe || c.busy || c.idle < g.num("full_open")*secondsInDay {
			continue
		}
		if b := all[best]; best == 0 || c.idle > b.idle || c.idle == b.idle && id < best {
			best = id
		}
	}
	return best
}

// rude reports whether a text contains one of the words. A star at the end stands for any ending.
func rude(text, words string) bool {
	text, words = withoutAccents.Replace(strings.ToLower(text)), withoutAccents.Replace(strings.ToLower(words))
	tokens := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" .,;:!?()\"'-_/*", r) })
	for _, w := range strings.Split(words, ",") {
		w = strings.TrimSpace(w)
		start, any := strings.CutSuffix(w, "*")
		if start == "" {
			continue
		}
		if strings.Contains(start, " ") && strings.Contains(text, start) || slices.ContainsFunc(tokens, func(t string) bool { return t == start || any && strings.HasPrefix(t, start) }) {
			return true
		}
	}
	return false
}
