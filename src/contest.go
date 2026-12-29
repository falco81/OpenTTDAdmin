package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A contest of companies that repeats every day, week or month and names its winners.

const (
	contestRule   = "contest"
	contestOption = "contest_state"
	pastContests  = 12
)

var contestKinds = []string{"value", "delivered", "vehicles", "rating"}

func contestName(what int64, lang string) string {
	if lang == "cs" {
		return []string{"růst hodnoty firmy", "přepravený náklad", "nová vozidla", "hodnocení firmy"}[what]
	}
	return []string{"growth of the company value", "delivered cargo", "new vehicles", "company rating"}[what]
}

func contestSentence(r ruleState, lang string) string {
	o := r.Options
	clock := fmt.Sprintf("%d:%02d", o["clock"]/60, o["clock"]%60)
	what := contestName(o["what"], lang)
	if lang == "cs" {
		when := []string{"každý týden, končí " + []string{"v neděli", "v pondělí", "v úterý", "ve středu", "ve čtvrtek", "v pátek", "v sobotu"}[o["day"]] + " v " + clock, "každý den, končí v " + clock, "každý měsíc, končí prvního v " + clock}[o["every"]]
		s := "Soutěž firem " + when + ". Rozhoduje " + what + ", pořadí ukáže !soutez."
		if o["prize"] > 0 {
			s += " Vítěz dostane {prize}."
		}
		return s
	}
	when := []string{"every week until " + time.Weekday(o["day"]).String() + " " + clock, "every day until " + clock, "every month until the first at " + clock}[o["every"]]
	s := "Contest of companies " + when + ". What counts: " + what + ", see !contest."
	if o["prize"] > 0 {
		s += " The winner gets {prize}."
	}
	return s
}

type contestFirm struct {
	Name   string `json:"name"`
	From   int64  `json:"from"`
	Last   int64  `json:"last"`
	Points int64  `json:"points"`
	ID     int    `json:"id"`
	Helped bool   `json:"helped,omitempty"` // had powers in this round, so it does not take part
}

type contestRun struct {
	What  int64                   `json:"what"`
	Every string                  `json:"every"` // the settings of its time
	From  time.Time               `json:"from"`
	End   time.Time               `json:"end"`
	Firms map[string]*contestFirm `json:"firms"`
}

type contestResult struct {
	End   time.Time     `json:"end"`
	What  int64         `json:"what"`
	Firms []contestFirm `json:"firms"` // the first three
}

type contest struct {
	mu     sync.Mutex
	loaded bool
	saved  time.Time
	Run    *contestRun     `json:"run"`
	Past   []contestResult `json:"past"`
}

// contestEnd finds the next end after a moment.
func contestEnd(o map[string]int64, now time.Time) time.Time {
	at := func(add int) time.Time {
		y, m, d := now.Date()
		if o["every"] == 2 {
			return time.Date(y, m+time.Month(add), 1, int(o["clock"]/60), int(o["clock"]%60), 0, 0, now.Location())
		}
		return time.Date(y, m, d+add, int(o["clock"]/60), int(o["clock"]%60), 0, 0, now.Location())
	}
	for i := 0; ; i++ {
		if t := at(i); t.After(now) && (o["every"] != 0 || int64(t.Weekday()) == o["day"]) {
			return t
		}
	}
}

func contestMeasure(what int64, c Company) int64 {
	switch what {
	case 1:
		return int64(c.Delivered)
	case 2:
		return (&seenCompany{Company: c}).vehicles()
	case 3:
		return int64(c.Rating)
	}
	return c.Value
}

// update counts the points of all companies.
func (n *contestRun) update(s Snapshot) {
	there := map[string]bool{}
	for _, c := range s.Companies {
		if c.AI || c.Founded == 0 {
			continue
		}
		key, v := fmt.Sprint(eraKey(s, c)), contestMeasure(n.What, c)
		there[key] = true
		f := n.Firms[key]
		if f == nil {
			f = &contestFirm{From: v, Last: v}
			n.Firms[key] = f
		}
		f.Name, f.ID, f.Helped = c.Name, c.ID, f.Helped || c.helped
		switch n.What {
		case 1: // the game counts from zero in every quarter
			if v >= f.Last {
				f.Points += v - f.Last
			} else {
				f.Points += v
			}
		case 3:
			f.Points = v
		default:
			f.Points = v - f.From
		}
		f.Last = v
	}
	for key := range n.Firms {
		if !there[key] {
			delete(n.Firms, key)
		}
	}
}

func (n *contestRun) ranking() []contestFirm {
	out := []contestFirm{}
	for _, f := range n.Firms {
		if !f.Helped {
			out = append(out, *f)
		}
	}
	slices.SortFunc(out, func(a, b contestFirm) int {
		return cmp.Or(cmp.Compare(b.Points, a.Points), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func contestPoints(what, n int64) string {
	switch what {
	case 0:
		return map[bool]string{true: "+", false: ""}[n >= 0] + pounds(n)
	case 3:
		return strconv.FormatInt(n, 10) + "/1000"
	}
	return thousands(strconv.FormatInt(max(0, n), 10))
}

func (c *contest) save(r *rules) {
	b, err := json.Marshal(c)
	if err == nil {
		err = r.srv.db.setOption(contestOption, string(b))
	}
	if err != nil {
		log.Printf("contest: %v", err)
	}
}

func (c *contest) look(ctx context.Context, r *rules, g *gameRules, s Snapshot, now time.Time) error {
	c.mu.Lock()
	if !c.loaded {
		text, err := r.srv.db.option(contestOption)
		if err != nil {
			c.mu.Unlock()
			return err
		}
		if text != "" {
			if err := json.Unmarshal([]byte(text), c); err != nil {
				log.Printf("contest: %v", err)
			}
		}
		c.loaded = true
	}
	if !g.on(contestRule) {
		if c.Run != nil {
			c.Run = nil
			c.save(r)
		}
		c.mu.Unlock()
		return nil
	}
	o := g.Rules[contestRule].Options
	every := fmt.Sprint(o["every"], o["day"], o["clock"])
	var over *contestRun
	started := false
	if n := c.Run; n != nil {
		n.update(s)
		if n.What == o["what"] && n.Every == every && !now.Before(n.End) {
			over = n
		}
	}
	if c.Run == nil || over != nil || c.Run.What != o["what"] || c.Run.Every != every {
		c.Run = &contestRun{What: o["what"], Every: every, From: now, End: contestEnd(o, now), Firms: map[string]*contestFirm{}}
		c.Run.update(s)
		started = true
	}
	var list []contestFirm
	if over != nil {
		list = over.ranking()
		// Nobody wins against nobody, or without having done anything.
		if len(list) < int(o["companies"]) || list[0].Points <= 0 {
			list = nil
		} else {
			c.Past = append([]contestResult{{over.End, over.What, list[:min(3, len(list))]}}, c.Past...)
			c.Past = c.Past[:min(len(c.Past), pastContests)]
		}
	}
	if started || now.Sub(c.saved) > time.Minute {
		c.saved = now
		c.save(r)
	}
	end := c.Run.End
	c.mu.Unlock()
	lang := map[bool]string{true: "cs", false: "en"}[g.Lang == "cs"]
	until := end.Format("2006-01-02 15:04")
	if lang == "cs" {
		until = end.Format("2. 1. 2006 15:04")
	}
	begin := happened{event: "contest_start", vars: map[string]string{"contest": contestName(o["what"], lang), "value": until}}
	if over == nil {
		if started {
			r.srv.messages.fire(context.WithoutCancel(ctx), begin)
			r.srv.hub.broadcast("rules", nil)
		}
		return nil
	}
	if list == nil {
		r.note("rule_contest", "–")
		return nil
	}
	vars := map[string]string{"contest": contestName(over.What, lang), "company": list[0].Name, "first": "", "second": "", "third": ""}
	for i, k := range []string{"first", "second", "third"} {
		if i < len(list) {
			vars[k] = fmt.Sprintf("%d. %s (%s)", i+1, list[i].Name, contestPoints(over.What, list[i].Points))
		}
	}
	r.note("rule_contest", "%s", strings.TrimSpace(vars["first"]))
	r.srv.messages.fire(context.WithoutCancel(ctx), happened{event: "contest_end", vars: vars})
	if prize := o["prize"]; prize > 0 {
		if err := r.give(ctx, list[0].ID, prize); err != nil {
			return fmt.Errorf("contest: %w", err)
		}
		r.note("rule_prize", "%s: %s", list[0].Name, pounds(prize))
	}
	return nil
}

// give adds money to a company.
func (r *rules) give(ctx context.Context, company int, n int64) error {
	rows, err := r.srv.script(ctx, company, "detail", nil)
	if err != nil {
		return err
	}
	var d struct{ Balance *int64 }
	if len(rows) != 1 || json.Unmarshal(rows[0], &d) != nil || d.Balance == nil {
		return errors.New("unexpected answer")
	}
	_, err = r.srv.script(ctx, company, "balance", map[string]any{"value": *d.Balance + n})
	return err
}

// lines answers !contest.
func (c *contest) lines(r *rules, now time.Time) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Run == nil {
		return r.said("There is no contest now.", "Teď se nesoutěží.")
	}
	left := int64(max(0, c.Run.End.Sub(now)).Minutes())
	span := func(lang string) string {
		switch {
		case left >= 2*24*60:
			return amount(left/(24*60), "days", lang, false)
		case left >= 120:
			return amount(left/60, "hours", lang, false)
		}
		return amount(max(1, left), "minutes", lang, false)
	}
	out := r.said("Contest: "+contestName(c.Run.What, "en")+". It ends in "+span("en")+".", "Soutěž: "+contestName(c.Run.What, "cs")+". Končí za "+span("cs")+".")
	for i, f := range c.Run.ranking() {
		if i == 5 {
			break
		}
		out = append(out, fmt.Sprintf("%d. %s: %s", i+1, f.Name, contestPoints(c.Run.What, f.Points)))
	}
	return out
}

// shown is for the web interface.
func (c *contest) shown(s Snapshot) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	past := c.Past
	if past == nil {
		past = []contestResult{}
	}
	if c.Run == nil {
		return map[string]any{"past": past}
	}
	return map[string]any{"past": past, "what": c.Run.What, "from": c.Run.From, "end": c.Run.End, "firms": c.Run.ranking()}
}
