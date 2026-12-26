package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"
)

// A new map by itself when the game reaches a year or a company a value.

const mapRule = "new_map"

type mapPlan struct {
	at    time.Time // when the new map comes
	said  int64     // minutes left at the last reminder
	tried time.Time
}

func mapSentence(r ruleState, lang string) string {
	year, value := strconv.FormatInt(r.Options["year"], 10), pounds(r.Options["value"])
	both, y, v := r.Options["year"] > 0 && r.Options["value"] > 0, r.Options["year"] > 0, r.Options["value"] > 0
	if lang == "cs" {
		switch {
		case both:
			return "Nová mapa začne v roce " + year + ", nebo když firma dosáhne hodnoty " + value + "."
		case y:
			return "Nová mapa začne v roce " + year + "."
		case v:
			return "Nová mapa začne, když některá firma dosáhne hodnoty " + value + "."
		}
		return "Nová mapa začne sama."
	}
	switch {
	case both:
		return "A new map starts in the year " + year + ", or when a company is worth " + value + "."
	case y:
		return "A new map starts in the year " + year + "."
	case v:
		return "A new map starts when a company is worth " + value + "."
	}
	return "A new map starts by itself."
}

// startingYear is the one of new maps.
func (s *server) startingYear() int64 {
	if n, err := strconv.ParseInt(s.newGameSettings()["game_creation.starting_year"], 10, 64); err == nil {
		return n
	}
	return 1950 // what the game uses when nothing else was chosen
}

func (g *gameRules) mapIsOver(s Snapshot, starting func() int64) bool {
	if year := g.opt(mapRule, "year"); year > 0 && int64(gameYear(s.Game.Date)) >= year && starting() < year {
		return true // otherwise one new map would follow another
	}
	if value := g.opt(mapRule, "value"); value > 0 {
		for _, c := range s.Companies {
			if !c.AI && c.Value >= value {
				return true
			}
		}
	}
	return false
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
	p := r.newMap
	if !g.on(mapRule) || p.at.IsZero() && now.Sub(p.tried) < 10*time.Minute || !g.mapIsOver(s, r.srv.startingYear) {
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
				r.sayAll("A new map starts in "+amount(n, "minutes", "en", false)+".", "Nová mapa začne za "+amount(n, "minutes", "cs", false)+".")
				break
			}
		}
		return nil
	}
	r.setPlan(mapPlan{tried: now})
	save := "before-new-map-" + now.Format("20060102-150405")
	if _, err := r.srv.saveAs(ctx, save); err != nil {
		return fmt.Errorf("new map: %w", err)
	}
	if err := r.srv.newMap(ctx); err != nil {
		return fmt.Errorf("new map: %w", err)
	}
	r.note("rule_map", "%s", save)
	return nil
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
