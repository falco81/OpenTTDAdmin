package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A new map by itself when the game reaches a year or a company a value.

const mapRule = "new_map"

type mapPlan struct {
	at    time.Time // when the new map comes
	said  int64     // minutes left at the last reminder
	tried time.Time // nothing is planned for a while after this
}

// mapLife says since when the running map is played, so that it can end after a time.
type mapLife struct {
	Seed    uint32
	Date    string    // of the game when the map began
	Began   time.Time // the same in the real world
	Pending bool      // the rule is just replacing the map
	Fresh   bool      // the map began with a saved game
	Rich    int64     // what the best company of that saved game was worth
}

const (
	lifeOption  = "map_life"
	mapBackup   = "before-new-map"
	settleTime  = 2 * time.Minute // in which companies of a loaded game become known
	failedPause = 50 * time.Minute
)

func mapSentence(r ruleState, lang string) string {
	begin, or, when := "A new map starts", ", or ", []string{}
	if r.From != "" {
		begin = "The map starts over"
	}
	year, years, days, value := r.Options["year"], r.Options["years"], r.Options["days"], r.Options["value"]
	if lang == "cs" {
		begin, or = "Nová mapa začne", ", nebo "
		if r.From != "" {
			begin = "Mapa začne znovu od začátku"
		}
		if year > 0 {
			when = append(when, fmt.Sprintf("v roce %d", year))
		}
		if years > 0 {
			when = append(when, fmt.Sprintf("po %d %s", years, czechForm(years, "herním roce", "herních letech", "herních letech")))
		}
		if days > 0 {
			when = append(when, "po "+amount(days, "days", lang, true))
		}
		if value > 0 {
			when = append(when, "když některá firma dosáhne hodnoty "+pounds(value))
		}
		if len(when) == 0 {
			return begin + "."
		}
		return begin + " " + strings.Join(when, or) + "."
	}
	if year > 0 {
		when = append(when, fmt.Sprintf("in the year %d", year))
	}
	if years > 0 {
		when = append(when, "after "+amount(years, "years", lang, false)+" of the game")
	}
	if days > 0 {
		when = append(when, "after "+amount(days, "days", lang, false))
	}
	if value > 0 {
		when = append(when, "when a company is worth "+pounds(value))
	}
	if len(when) == 0 {
		return begin + " by itself."
	}
	return begin + " " + strings.Join(when, or) + "."
}

const longestServerName = 79 // bytes, a limit of the game

// restartText is the value {restart} in the name of the server.
func restartText(r ruleState, lang string) string {
	year, years, days, value, when := r.Options["year"], r.Options["years"], r.Options["days"], r.Options["value"], []string{}
	if lang == "cs" {
		if year > 0 {
			when = append(when, fmt.Sprintf("v roce %d", year))
		}
		if years > 0 {
			when = append(when, fmt.Sprintf("po %d %s", years, czechForm(years, "herním roce", "herních letech", "herních letech")))
		}
		if days == 1 {
			when = append(when, "každý den")
		} else if days > 0 {
			when = append(when, fmt.Sprintf("%s %d %s", czechForm(days, "každý", "každé", "každých"), days, czechForm(days, "den", "dny", "dní")))
		}
		if value > 0 {
			when = append(when, "při "+pounds(value))
		}
		if !r.On || len(when) == 0 {
			return "bez restartu mapy"
		}
		return "restart mapy " + strings.Join(when, " nebo ")
	}
	if year > 0 {
		when = append(when, fmt.Sprintf("in %d", year))
	}
	if years > 0 {
		when = append(when, "after "+amount(years, "game years", "en", false))
	}
	if days == 1 {
		when = append(when, "every day")
	} else if days > 0 {
		when = append(when, "every "+amount(days, "days", "en", false))
	}
	if value > 0 {
		when = append(when, "at "+pounds(value))
	}
	if !r.On || len(when) == 0 {
		return "no map restart"
	}
	return "map restart " + strings.Join(when, " or ")
}

// serverName is the name that the rule gives to the server, empty when it does not care.
func (g *gameRules) serverName() string {
	r := g.Rules[mapRule]
	return strings.ReplaceAll(r.Server, "{restart}", restartText(r, g.Lang))
}

func (r *rules) nameServer(ctx context.Context, g *gameRules) error {
	const setting = "network.server_name"
	name := g.serverName()
	if name == r.server {
		return nil
	}
	if name != "" {
		old, same, err := r.srv.readSetting(ctx, setting, name)
		if err != nil {
			return err
		}
		if !same {
			if _, err := r.srv.game.rcon(ctx, "setting "+setting+" "+quote(name)); err != nil {
				return err
			}
			if _, same, err = r.srv.readSetting(ctx, setting, name); err != nil {
				return err
			} else if same {
				r.srv.game.rcon(ctx, "saveconfig")
				r.note("rule_server_name", "%s → %s", old, name)
			} else {
				log.Printf("rules: the game did not take the name %q", name)
			}
		}
		// Stored settings come back after every connection, so this one has to be the same.
		if err := r.srv.db.setManaged(setting, name, rulesName); err != nil {
			return err
		}
		r.srv.game.setServer(name)
	}
	r.server = name
	return nil
}

// startingYear is the one of new maps.
func (s *server) startingYear() int64 {
	if n, err := strconv.ParseInt(s.newGameSettings()["game_creation.starting_year"], 10, 64); err == nil {
		return n
	}
	return 1950 // what the game uses when nothing else was chosen
}

// gameDay puts dates of the game in order. Their years can have more than four digits.
func gameDay(date string) (n int64) {
	for i, p := range strings.SplitN(date, "-", 3) {
		v, _ := strconv.ParseInt(p, 10, 64)
		n = n*[]int64{0, 12, 31}[i] + v
	}
	return n
}

func (g *gameRules) mapIsOver(s Snapshot, l mapLife, starting func() int64, now time.Time) bool {
	from := g.Rules[mapRule].From != ""
	if year := g.opt(mapRule, "year"); year > 0 && int64(gameYear(s.Game.Date)) >= year && int64(gameYear(l.Date)) < year && (from || starting() < year) {
		return true // otherwise one new map would follow another
	}
	if years := g.opt(mapRule, "years"); years > 0 && gameDay(s.Game.Date)-gameDay(l.Date) >= years*12*31 {
		return true
	}
	if days := g.opt(mapRule, "days"); days > 0 && now.Sub(l.Began) >= time.Duration(days)*24*time.Hour {
		return true
	}
	if value := g.opt(mapRule, "value"); value > 0 && !(l.Fresh && (l.Rich >= value || now.Sub(l.Began) < settleTime)) {
		return richest(s) >= value
	}
	return false
}

func richest(s Snapshot) (v int64) {
	for _, c := range s.Companies {
		if !c.AI && !c.helped {
			v = max(v, c.Value)
		}
	}
	return v
}

// next is what is known about the map now. A map that the rule has just started begins today,
// others at their own starting year.
func (l mapLife) next(s Snapshot, loaded bool, born func() string, now time.Time) mapLife {
	fresh := l.Fresh && now.Sub(l.Began) < settleTime // its seed and date may come a moment later
	switch {
	case fresh && (l.Seed != s.Game.Seed || gameDay(s.Game.Date) < gameDay(l.Date)):
		return mapLife{Seed: s.Game.Seed, Date: s.Game.Date, Began: l.Began, Fresh: true, Rich: richest(s)}
	case l.Pending && loaded:
		return mapLife{Seed: s.Game.Seed, Date: s.Game.Date, Began: now, Fresh: true, Rich: richest(s)}
	case l.Date == "" || l.Seed != s.Game.Seed:
		return mapLife{Seed: s.Game.Seed, Date: born(), Began: now}
	case gameDay(s.Game.Date) < gameDay(l.Date): // an older save of the same map
		return mapLife{Seed: s.Game.Seed, Date: s.Game.Date, Began: now}
	case fresh:
		l.Rich = max(l.Rich, richest(s))
	}
	return l
}

func (r *rules) saveLife(l mapLife) error {
	b, _ := json.Marshal(l)
	if err := r.srv.db.setOption(lifeOption, string(b)); err != nil {
		return err
	}
	r.mu.Lock()
	r.mapLife = l
	r.mu.Unlock()
	return nil
}

func (r *rules) followMap(ctx context.Context, s Snapshot, now time.Time) (mapLife, error) {
	r.mu.RLock()
	old := r.mapLife
	r.mu.RUnlock()
	first := r.mapLoads < 0
	if first {
		text, err := r.srv.db.option(lifeOption)
		if err != nil {
			return old, err
		}
		if text != "" {
			if err := json.Unmarshal([]byte(text), &old); err != nil {
				log.Printf("life of the map: %v", err)
			}
		}
	}
	l := old.next(s, first || s.Game.Loads != r.mapLoads, func() string {
		born := s.Game.Date
		if v, _, err := r.srv.readSetting(ctx, "game_creation.starting_year", ""); err == nil && v != "" && gameDay(v+"-1-1") < gameDay(born) {
			born = v + "-01-01"
		}
		return born
	}, now)
	if first || l != old {
		if err := r.saveLife(l); err != nil {
			return l, err
		}
	}
	r.mapLoads = s.Game.Loads
	return l, nil
}

// mapSaveName is the name of the save that is made before the map ends.
func mapSaveName(name, date string, now time.Time) string {
	if name == "" {
		name = mapBackup
	}
	return strings.ReplaceAll(name, "{year}", strconv.Itoa(gameYear(date))) + "-" + now.Format("20060102-150405")
}

func validMapSave(name string) bool {
	n := mapSaveName(name, "1950-01-01", time.Now())
	return len(name) <= 60 && name == strings.TrimSpace(name) && saveName.MatchString(n) && !strings.Contains(n, "..")
}

func (r *rules) setPlan(p mapPlan) {
	r.mu.Lock()
	changed := !r.newMap.at.Equal(p.at)
	r.newMap = p
	r.mu.Unlock()
	if changed {
		r.srv.hub.broadcast("rules", nil)
	}
}

func (r *rules) plannedMap() *time.Time {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.newMap.at.IsZero() {
		return nil
	}
	at := r.newMap.at
	return &at
}

func (r *rules) planMap(ctx context.Context, g *gameRules, s Snapshot, now time.Time) error {
	if err := r.nameServer(ctx, g); err != nil {
		return err
	}
	life, err := r.followMap(ctx, s, now)
	if err != nil {
		return err
	}
	p, rule := r.newMap, g.Rules[mapRule]
	if !g.on(mapRule) || p.at.IsZero() && now.Sub(p.tried) < 10*time.Minute || !g.mapIsOver(s, life, r.srv.startingYear, now) {
		if !p.at.IsZero() {
			r.setPlan(mapPlan{})
		}
		return nil
	}
	if p.at.IsZero() {
		n := g.opt(mapRule, "notice")
		r.setPlan(mapPlan{at: now.Add(time.Duration(n) * time.Minute), said: n})
		r.note("rule_map", "%d min", n)
		r.srv.messages.fire(context.WithoutCancel(ctx), happened{event: "map_change", vars: map[string]string{"value": strconv.FormatInt(n, 10)}})
		return nil
	}
	if left := p.at.Sub(now); left > 0 {
		for _, n := range []int64{5, 1} {
			if left <= time.Duration(n)*time.Minute && p.said > n {
				p.said = n
				r.setPlan(p)
				en, cs := "A new map starts in ", "Nová mapa začne za "
				if rule.From != "" {
					en, cs = "The map starts over in ", "Mapa začne znovu za "
				}
				r.sayAll(en+amount(n, "minutes", "en", false)+".", cs+amount(n, "minutes", "cs", false)+".")
				break
			}
		}
		return nil
	}
	r.setPlan(mapPlan{tried: now})
	save, err := r.replaceMap(ctx, rule, life, s.Game.Date, now)
	if err != nil {
		r.setPlan(mapPlan{tried: now.Add(failedPause)}) // players would get the notice again and again
		r.note("rule_map_failed", "%v", err)
		return fmt.Errorf("new map: %w", err)
	}
	if rule.From != "" {
		save += " → " + rule.From
	}
	r.note("rule_map", "%s", save)
	return nil
}

func (r *rules) replaceMap(ctx context.Context, rule ruleState, life mapLife, date string, now time.Time) (string, error) {
	from, err := (*addonFile)(nil), error(nil)
	if mapSource.MatchString(rule.From) {
		if from, err = r.srv.addons.sourceFile(ctx, rule.From); err != nil {
			return "", err
		}
	} else if rule.From != "" { // the running game goes on when there is nothing to start from
		if p, ok := r.srv.savePath(rule.From, false); !ok || waitComplete(ctx, p) != nil {
			return "", fmt.Errorf("%s is missing or damaged", rule.From)
		}
	}
	save := mapSaveName(rule.Save, date, now)
	if _, err := r.srv.saveAs(ctx, save); err != nil {
		return "", err
	}
	next := life
	next.Pending = true
	if err := r.saveLife(next); err != nil {
		return "", err
	}
	if from != nil {
		err = r.srv.addons.playMap(ctx, from, nil)
	} else if rule.From != "" {
		err = r.srv.startFrom(ctx, rule.From)
	} else {
		err = r.srv.newMap(ctx)
	}
	if err != nil {
		return "", errors.Join(err, r.saveLife(life))
	}
	return save, nil
}

// noMapSave says that the save chosen for the next map is gone.
func (s *server) noMapSave(g *gameRules) bool {
	name := g.Rules[mapRule].From
	if name == "" {
		return false
	}
	if mapSource.MatchString(name) {
		_, err := s.addons.sourceFile(context.Background(), name)
		return err != nil
	}
	p, ok := s.savePath(name, false)
	if ok {
		_, err := os.Stat(p)
		ok = err == nil
	}
	return !ok
}

func (r *rules) mapSince() map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.mapLife.Date == "" {
		return nil
	}
	return map[string]any{"date": r.mapLife.Date, "began": r.mapLife.Began}
}

// startFrom loads a saved game. It is a copy, so the file itself never changes.
func (s *server) startFrom(ctx context.Context, name string) error {
	if s.mods.working() {
		return codeError("bad_request")
	}
	p, ok := s.savePath(name, false)
	if !ok {
		return codeError("bad_name")
	}
	if err := copyFile(p, filepath.Join(s.saveDir(false), loadSlot+".sav")); err != nil {
		return err
	}
	err := s.loadFromSlot(ctx)
	var no refused
	if err != nil && !errors.As(err, &no) {
		log.Printf("load: %v", err) // the game may leave without an answer
		return nil
	}
	return err
}

// newMap starts a new map with the settings and mods chosen for it.
func (s *server) newMap(ctx context.Context) error {
	if s.mods.working() {
		return codeError("bad_request")
	}
	if err := s.mods.prepareNew(ctx); err != nil {
		return err
	}
	if _, err := s.game.rcon(ctx, "newgame"); err != nil {
		log.Printf("new map: %v", err) // the game may leave without an answer
	}
	return nil
}

// Texts of the messages that these rules switch on.
var ruleEventTexts = map[string][2]string{
	"contest_start": {"A new contest has started: {contest}. It ends on {value}.", "Začíná nová soutěž: {contest}. Končí {value}."},
	"contest_end":   {"The contest is over! {company} wins.\n{first}\n{second}\n{third}", "Soutěž skončila! Vyhrává {company}.\n{first}\n{second}\n{third}"},
	"map_change":    {"This map is ending. A new one starts in {value} min.", "Tahle mapa končí. Nová začne za {value} min."},
}

func ruleEventText(event, lang string) string {
	t := ruleEventTexts[event]
	switch lang {
	case "cs":
		return t[1]
	case "both":
		return t[1] + "\n\n" + t[0]
	}
	return t[0]
}

func (m *messages) rulesLang() string {
	text, err := m.srv.db.option(rulesOption)
	if err == nil {
		if g, err := parseRules(text); err == nil {
			return g.Lang
		}
	}
	return "en"
}
