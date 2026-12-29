package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// rules watches the game and carries the rules out.
type rules struct {
	srv *server

	saving sync.Mutex
	mu     sync.RWMutex
	set    *gameRules
	life   map[openCompany]*companyLife
	owners map[int][]string // keys with permanent access, as of the last look

	// Only for the loop.
	loads   int
	since   time.Time // when this game was first seen
	looked  time.Time
	known   map[string]bool // companies that are not new
	born    map[string]time.Time
	named   map[uint32]time.Time // since when somebody has a standard name
	watched map[uint32]time.Time // since when somebody only watches

	names    nameWatch
	votes    votes
	contest  contest
	newMap   mapPlan
	mapLife  mapLife
	server   string // the name given by a rule
	mapLoads int    // of the game when the life of the map was last looked at, -1 at first
	guests   guests

	chatMu sync.Mutex
	warned map[string]*warnings
	penal  penalties
	turned uint32 // the last client that was turned away
	spoke  map[uint32][]time.Time
}

type companyLife struct {
	Idle      int64
	Protected bool
}

func (r *rules) load() error {
	v, err := r.srv.db.option(rulesOption)
	if err != nil {
		return err
	}
	set, err := parseRules(v)
	if err != nil {
		return err
	}
	rows, err := r.srv.db.db.Query(`SELECT company,era,idle,protected FROM company_life`)
	if err != nil {
		return err
	}
	defer rows.Close()
	life := map[openCompany]*companyLife{}
	for rows.Next() {
		var c openCompany
		l := &companyLife{}
		if err := rows.Scan(&c.ID, &c.Era, &l.Idle, &l.Protected); err != nil {
			return err
		}
		life[c] = l
	}
	r.mu.Lock()
	r.set, r.life = set, life
	r.mu.Unlock()
	return rows.Err()
}

func (r *rules) current() *gameRules {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.set
}

func (r *rules) text() string {
	if g := r.current(); g != nil {
		return g.text()
	}
	return ""
}

// change replaces the time a company was alone or its protection.
func (r *rules) change(c openCompany, f func(*companyLife)) {
	r.mu.Lock()
	l := r.life[c]
	if l == nil {
		l = &companyLife{}
		r.life[c] = l
	}
	f(l)
	v := *l
	r.mu.Unlock()
	if _, err := r.srv.db.db.Exec(`REPLACE INTO company_life (company,era,idle,protected) VALUES (?,?,?,?)`, c.ID, c.Era, v.Idle, v.Protected); err != nil {
		log.Printf("rules: %v", err)
	}
}

// touch starts the time of a company again, for example after an administrator has locked it.
func (r *rules) touch(id int) {
	if era, ok := r.srv.companyEra(id); ok {
		r.change(openCompany{id, era}, func(l *companyLife) { l.Idle = 0 })
	}
}

func (r *rules) forget(c openCompany) {
	r.mu.Lock()
	delete(r.life, c)
	r.mu.Unlock()
	r.srv.db.db.Exec(`DELETE FROM company_life WHERE company=? AND era=?`, c.ID, c.Era)
}

func (r *rules) note(action, format string, v ...any) {
	if err := r.srv.db.addAudit(rulesName, action, fmt.Sprintf(format, v...)); err != nil {
		log.Printf("audit: %v", err)
	}
	r.srv.hub.broadcast("rules", nil)
}

// tell writes to one player in the language of the rules.
func (r *rules) tell(id uint32, en, cs string) {
	for _, t := range r.said(en, cs) {
		r.srv.game.tell(id, t)
	}
}

func (r *rules) said(en, cs string) []string {
	switch r.current().Lang {
	case "cs":
		return []string{cs}
	case "both":
		return []string{cs, en}
	}
	return []string{en}
}

func (r *rules) kick(ctx context.Context, c Client, rule, en, cs string) {
	visit := r.srv.history.visitOf(c) // it is over as soon as the player is gone
	if _, err := r.srv.game.rcon(ctx, fmt.Sprintf("kick %d %s", c.ID, quote(strings.Join(r.said(en, cs), " / ")))); err != nil {
		log.Printf("rules: %v", err)
		return
	}
	r.note("rule_kick", "%s: %s", rule, c.Name)
	r.srv.history.store(ChatMessage{Kind: "rule_kick", Author: c.Name, Company: c.Company, Text: rule, visit: visit})
}

/* ---- the loop ---- */

func (r *rules) watch(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			c, cancel := context.WithTimeout(ctx, 90*time.Second)
			if err := r.look(c, r.srv.game.snapshot(), now); err != nil && ctx.Err() == nil {
				log.Printf("rules: %v", err)
			}
			cancel()
		}
	}
}

func eraKey(s Snapshot, c Company) openCompany {
	return openCompany{c.ID, fmt.Sprintf("%d/%d", s.Game.Seed, c.Founded)}
}

func (r *rules) look(ctx context.Context, s Snapshot, now time.Time) error {
	if !s.Game.Connected || s.Game.Date == "" {
		r.known, r.looked = nil, time.Time{}
		return nil
	}
	if r.known == nil || r.loads != s.Game.Loads {
		r.loads, r.since, r.looked = s.Game.Loads, now, time.Time{}
		r.known, r.born = map[string]bool{}, map[string]time.Time{}
		r.named, r.watched = map[uint32]time.Time{}, map[uint32]time.Time{}
		r.guests.met = map[uint32]bool{}
		r.setPlan(mapPlan{})
	}
	r.release(ctx, now)
	r.votes.look(ctx, r, s, now)
	// Companies arrive one after another, and players need a while to come back after a load.
	if now.Sub(r.since) < 10*time.Second {
		for _, c := range s.Companies {
			r.known[fmt.Sprint(eraKey(s, c))] = true
		}
		for _, c := range s.Clients {
			r.guests.met[c.ID] = true
		}
		return nil
	}
	g := r.current()
	r.welcome(ctx, g, s)
	r.visitors(ctx, g, s, now)
	return errors.Join(r.contest.look(ctx, r, g, s, now), r.planMap(ctx, g, s, now), r.founded(ctx, g, s, now), r.claims(ctx, g, s), r.away(ctx, g, s, now))
}

// welcome looks at players who have just come.
func (r *rules) welcome(ctx context.Context, g *gameRules, s Snapshot) {
	here := map[uint32]bool{}
	for _, c := range s.Clients {
		here[c.ID] = true
		if r.guests.met[c.ID] || c.Web || c.Key == "" || !c.joined {
			continue
		}
		r.guests.met[c.ID] = true
		if r.noPlace(ctx, g, s, c) {
			continue
		}
		r.ownerNotice(g, s, c)
	}
	for id := range r.guests.met {
		if !here[id] {
			delete(r.guests.met, id)
		}
	}
}

var standardName = regexp.MustCompile(`(?i)^(player|hráč)( ?#?\d+)?$`)

// visitors looks after names and spectators.
func (r *rules) visitors(ctx context.Context, g *gameRules, s Snapshot, now time.Time) {
	here := map[uint32]bool{}
	timed := func(m map[uint32]time.Time, c Client, applies bool, rule string) (first, over bool) {
		if !g.on(rule) || !applies {
			delete(m, c.ID)
			return false, false
		}
		if _, ok := m[c.ID]; !ok {
			m[c.ID] = now
			return true, false
		}
		return false, now.Sub(m[c.ID]) >= time.Duration(g.num(rule))*time.Minute
	}
	for _, c := range people(s) {
		if !c.joined || r.srv.free(c.Key) {
			continue
		}
		here[c.ID] = true
		first, over := timed(r.named, c, standardName.MatchString(c.Name), "real_name")
		if first {
			n := g.num("real_name")
			r.tell(c.ID, "Please choose a name of your own, otherwise you will be disconnected in "+amount(n, "minutes", "en", false)+".",
				"Zvol si prosím vlastní jméno, jinak tě server za "+amount(n, "minutes", "cs", false)+" odpojí.")
		}
		if over {
			delete(r.named, c.ID)
			r.punish(ctx, c, "real_name", "Choose a name of your own and come back.", "Zvol si vlastní jméno a vrať se.")
			continue
		}
		if _, over = timed(r.watched, c, c.Company == spectator, "spectators"); over {
			delete(r.watched, c.ID)
			r.punish(ctx, c, "spectators", "You have only been watching for a long time.", "Dlouho jen přihlížíš.")
		}
	}
	for _, m := range []map[uint32]time.Time{r.named, r.watched} {
		for id := range m {
			if !here[id] {
				delete(m, id)
			}
		}
	}
}

// permanentKeys returns who owns the companies: access that does not come from an open company.
func (r *rules) permanentKeys(ctx context.Context) (map[int][]string, error) {
	keys, err := r.srv.companyKeys(ctx)
	if err != nil {
		return nil, err
	}
	for id := range keys {
		temporary, err := r.srv.temporaryKeys(id)
		if err != nil {
			return nil, err
		}
		keys[id] = slices.DeleteFunc(keys[id], func(k string) bool { return temporary[k] })
	}
	r.mu.Lock()
	r.owners = keys
	r.mu.Unlock()
	return keys, nil
}

func (r *rules) ownersNow() map[int][]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.owners
}

// owned lists the companies of a key except one.
func owned(owners map[int][]string, key string, except int) (n int) {
	for id, keys := range owners {
		if id != except && slices.Contains(keys, key) {
			n++
		}
	}
	return n
}

// founded looks at new companies.
func (r *rules) founded(ctx context.Context, g *gameRules, s Snapshot, now time.Time) error {
	there := map[string]bool{}
	for _, c := range s.Companies {
		there[fmt.Sprint(eraKey(s, c))] = true
	}
	// A later company may have the same number and even the same year.
	for key := range r.known {
		if !there[key] {
			delete(r.known, key)
		}
	}
	for key := range r.born {
		if !there[key] {
			delete(r.born, key)
		}
	}
	for _, c := range s.Companies {
		id := eraKey(s, c)
		key := fmt.Sprint(id)
		if r.known[key] || c.AI || c.Founded == 0 {
			continue
		}
		if _, ok := r.born[key]; !ok {
			r.born[key] = now
		}
		age := now.Sub(r.born[key])
		if age < 4*time.Second {
			continue
		}
		if age > time.Minute || !g.on("one_company") && !g.on("start_bonus") {
			r.known[key] = true
			continue
		}
		i := slices.IndexFunc(s.Clients, func(p Client) bool { return p.Company == c.ID && !p.Web && p.Key != "" })
		if i < 0 {
			continue // the key may take a moment
		}
		p := s.Clients[i]
		owners, err := r.permanentKeys(ctx)
		if err != nil {
			return err
		}
		r.known[key] = true
		if n := g.num("one_company"); g.on("one_company") && !r.srv.free(p.Key) && int64(owned(owners, p.Key, c.ID)) >= n {
			if err := r.remove(ctx, id, true); err != nil {
				return err
			}
			r.tell(p.ID, "You already have a company. At most "+strconv.FormatInt(n, 10)+" per player, so the new one was removed.",
				"Firmu už máš. Na hráče je jich nejvýš "+strconv.FormatInt(n, 10)+", takže se ta nová zase smazala.")
			r.note("rule_one_company", "%s: %s", p.Name, c.Name)
			continue
		}
		if g.on("start_bonus") {
			if err := r.bonus(ctx, g.num("start_bonus"), s.Game.Seed, c, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// bonus gives money for the first company of a player in this game.
func (r *rules) bonus(ctx context.Context, n int64, seed uint32, c Company, p Client) error {
	rows, err := r.srv.script(ctx, c.ID, "detail", nil)
	if err != nil {
		return fmt.Errorf("start_bonus: %w", err)
	}
	var d struct{ Balance *int64 }
	if len(rows) != 1 || json.Unmarshal(rows[0], &d) != nil || d.Balance == nil {
		return errors.New("start_bonus: unexpected answer")
	}
	res, err := r.srv.db.db.Exec(`INSERT IGNORE INTO rule_bonus (seed,pubkey) VALUES (?,?)`, seed, p.Key)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return nil // had it before
	}
	if _, err := r.srv.script(ctx, c.ID, "balance", map[string]any{"value": *d.Balance + n}); err != nil {
		r.srv.db.db.Exec(`DELETE FROM rule_bonus WHERE seed=? AND pubkey=?`, seed, p.Key)
		return fmt.Errorf("start_bonus: %w", err)
	}
	r.tell(p.ID, "Welcome! Your new company got "+pounds(n)+".", "Vítej! Tvá nová firma dostala "+pounds(n)+".")
	r.note("rule_bonus", "%s: %s", p.Name, pounds(n))
	return nil
}

/* ---- absent owners ---- */

func (r *rules) openedByRule() ([]openCompany, error) {
	rows, err := r.srv.db.db.Query(`SELECT company,era FROM open_companies WHERE author=?`, ruleAuthor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []openCompany{}
	for rows.Next() {
		var c openCompany
		if err := rows.Scan(&c.ID, &c.Era); err != nil {
			return nil, err
		}
		if era, ok := r.srv.companyEra(c.ID); ok && era == c.Era {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// reserved reports whether a player may not get access to an open company, because it waits for
// somebody without a company of their own.
func (r *rules) reserved(id int, key string, byRule []openCompany) bool {
	return r.current().on("away_claim") && slices.ContainsFunc(byRule, func(c openCompany) bool { return c.ID == id }) && owned(r.ownersNow(), key, id) > 0
}

// claims gives companies that wait for a player to the first one, or back to their owner.
func (r *rules) claims(ctx context.Context, g *gameRules, s Snapshot) error {
	list, err := r.openedByRule()
	if err != nil || len(list) == 0 {
		return err
	}
	for _, c := range list {
		i := slices.IndexFunc(s.Companies, func(x Company) bool { return x.ID == c.ID })
		if i < 0 {
			continue
		}
		firm := s.Companies[i]
		back := func(keys []string) (Client, bool) {
			for _, p := range s.Clients {
				if p.Key != "" && slices.Contains(keys, p.Key) {
					return p, true
				}
			}
			return Client{}, false
		}
		inside := slices.DeleteFunc(slices.Clone(s.Clients), func(p Client) bool { return p.Company != c.ID || p.Web || p.Key == "" })
		_, returned := back(r.ownersNow()[c.ID])
		if !returned && (len(inside) == 0 || !g.on("away_claim")) {
			continue
		}
		owners, err := r.permanentKeys(ctx) // nobody loses a company because of an old list
		if err != nil {
			return err
		}
		if p, ok := back(owners[c.ID]); ok {
			if err := r.srv.lockCompany(ctx, c.ID); err != nil {
				return err
			}
			r.touch(c.ID)
			r.tell(p.ID, "Welcome back! Your company "+firm.Name+" was open to everyone and is locked again.", "Vítej zpátky! Tvá firma "+firm.Name+" byla otevřená všem a zase se zamkla.")
			r.note("rule_returned", "%s: %s", firm.Name, p.Name)
			continue
		}
		if !g.on("away_claim") {
			continue
		}
		for _, p := range inside {
			if owned(owners, p.Key, c.ID) > 0 {
				if _, err := r.srv.game.rcon(ctx, fmt.Sprintf("move %d %d", p.ID, spectator)); err != nil {
					return err
				}
				if err := r.srv.changeKey(ctx, c.ID, p.Key, false); err != nil {
					return err
				}
				r.tell(p.ID, "This company waits for a player without a company of their own.", "Tahle firma čeká na hráče, který vlastní firmu nemá.")
				continue
			}
			if err := r.claim(ctx, c, firm, p, inside); err != nil {
				return err
			}
			break
		}
	}
	return nil
}

func (r *rules) claim(ctx context.Context, c openCompany, firm Company, p Client, inside []Client) error {
	srv := r.srv
	if err := srv.changeKey(ctx, c.ID, p.Key, true); err != nil {
		return err
	}
	srv.keepAccess(c.ID, p.Key)
	if err := srv.lockCompany(ctx, c.ID); err != nil {
		return err
	}
	keys, err := srv.companyKeys(ctx)
	if err != nil {
		return err
	}
	for _, k := range keys[c.ID] {
		if k != p.Key {
			if err := srv.changeKey(ctx, c.ID, k, false); err != nil {
				return err
			}
		}
	}
	if err := srv.setCompanyPassword(c.ID, "", ""); err != nil {
		return err
	}
	for _, o := range inside {
		if o.ID != p.ID {
			srv.game.rcon(ctx, fmt.Sprintf("move %d %d", o.ID, spectator))
			r.tell(o.ID, "This company has a new owner now.", "Tahle firma už má nového majitele.")
		}
	}
	r.touch(c.ID)
	r.permanentKeys(ctx)
	r.tell(p.ID, "The company "+firm.Name+" is yours now. Nobody else can join it.", "Firma "+firm.Name+" je teď tvoje. Nikdo jiný do ní nevstoupí.")
	r.note("rule_claimed", "%s: %s", firm.Name, p.Name)
	srv.messages.fire(context.WithoutCancel(ctx), happened{event: "company_claimed", company: c.ID, client: p.ID, vars: map[string]string{"company": firm.Name, "player": p.Name}})
	return nil
}

// around says for every company whether somebody plays it. A browser counts only for an owner,
// because an administrator may just look into a company.
func (r *rules) around(s Snapshot, owners map[int][]string) map[int]awayCompany {
	out := map[int]awayCompany{}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, c := range s.Companies {
		if c.AI {
			continue
		}
		a := awayCompany{open: c.Open, value: c.Value, vehicles: int((&seenCompany{Company: c}).vehicles()), safe: slices.Contains(c.Powers, "safe")}
		if l := r.life[eraKey(s, c)]; l != nil {
			a.idle, a.protected = l.Idle, l.Protected
		}
		for _, p := range s.Clients {
			if p.Company == c.ID && !p.Web || p.Key != "" && slices.Contains(owners[c.ID], p.Key) {
				a.busy, a.idle = true, 0
			}
		}
		out[c.ID] = a
	}
	return out
}

// away counts once a minute how long companies are alone. Only time in which the server runs counts.
func (r *rules) away(ctx context.Context, g *gameRules, s Snapshot, now time.Time) error {
	if r.looked.IsZero() {
		r.looked = now
	}
	passed := now.Sub(r.looked)
	if passed < time.Minute {
		return nil
	}
	r.looked = now
	owners, err := r.permanentKeys(ctx)
	if err != nil {
		return err
	}
	all := r.around(s, owners)
	for _, c := range s.Companies {
		a, ok := all[c.ID]
		if !ok {
			continue
		}
		if !a.busy {
			a.idle += int64(min(passed, 2*time.Minute).Seconds())
			all[c.ID] = a
		}
		r.change(eraKey(s, c), func(l *companyLife) { l.Idle = a.idle })
	}
	r.srv.hub.broadcast("rules", nil)
	if r.srv.mods.working() {
		return nil
	}
	for _, c := range s.Companies {
		a, ok := all[c.ID]
		if !ok {
			continue
		}
		rule, in := g.next(a)
		if rule == "" || in > 0 {
			continue
		}
		if rule == "away_open" {
			if err := r.open(ctx, c, a.idle, rule); err != nil {
				return err
			}
			a.open = true
			all[c.ID] = a
			continue
		}
		if err := r.expire(ctx, s, c, a.idle, rule); err != nil {
			return err
		}
		delete(all, c.ID)
	}
	if g.on("full_open") {
		if id := g.longestAway(all, r.places(ctx)); id != 0 {
			for _, c := range s.Companies {
				if c.ID == id {
					return r.open(ctx, c, all[id].idle, "full_open")
				}
			}
		}
	}
	return nil
}

var settingValue = regexp.MustCompile(`is:? '?(\d+)`)

// limit reads a number from the settings of the game.
func (r *rules) limit(ctx context.Context, setting string, standard int) int {
	out, err := r.srv.game.rcon(ctx, "setting "+setting)
	if m := settingValue.FindStringSubmatch(strings.Join(out, " ")); err == nil && m != nil {
		if n, _ := strconv.Atoi(m[1]); n > 0 {
			return n
		}
	}
	return standard
}

func (r *rules) places(ctx context.Context) int {
	return min(r.limit(ctx, "network.max_companies", standardMax), standardMax)
}

// sayAll writes to everybody in the language of the rules.
func (r *rules) sayAll(en, cs string) {
	for _, t := range r.said(en, cs) {
		if err := r.srv.game.announce(3, 0, 0, t); err != nil {
			log.Printf("rules: %v", err)
			return
		}
		r.srv.history.told("notice", nil, 0, t)
	}
}

func (r *rules) open(ctx context.Context, c Company, idle int64, rule string) error {
	if err := r.srv.openCompany(ctx, c.ID, ruleAuthor); err != nil {
		return err
	}
	// A company that was alone for ages is still open for as long as the rules promise.
	if limit := r.current().num("away_open") * secondsInDay; rule == "away_open" && idle > limit {
		r.change(eraKey(r.srv.game.snapshot(), c), func(l *companyLife) { l.Idle = limit })
	}
	days := strconv.FormatInt(idle/secondsInDay, 10)
	r.note("rule_opened", "%s: %s, %s days", rule, c.Name, days)
	r.srv.messages.fire(context.WithoutCancel(ctx), happened{event: "company_opened", company: c.ID, vars: map[string]string{"company": c.Name, "value": days}})
	return nil
}

// expire deletes a company after saving the game, so that it can be brought back for a week.
func (r *rules) expire(ctx context.Context, s Snapshot, c Company, idle int64, rule string) error {
	if slices.ContainsFunc(r.srv.game.snapshot().Clients, func(p Client) bool { return p.Company == c.ID }) {
		return nil // somebody is looking at it
	}
	save := "before-rules-" + strings.ToLower(time.Now().Weekday().String()[:3])
	if _, err := r.srv.saveAs(ctx, save); err != nil {
		return err
	}
	if err := r.remove(ctx, eraKey(s, c), false); err != nil {
		return err
	}
	days := strconv.FormatInt(idle/secondsInDay, 10)
	r.note("rule_deleted", "%s: %s, %s days, %s", rule, c.Name, days, save)
	r.srv.messages.fire(context.WithoutCancel(ctx), happened{event: "company_expired", vars: map[string]string{"company": c.Name, "value": days}})
	return nil
}

// remove deletes a company. The game does that only when nobody is inside.
func (r *rules) remove(ctx context.Context, c openCompany, empty bool) error {
	g := r.srv.game
	for range 5 {
		if era, ok := r.srv.companyEra(c.ID); !ok || era != c.Era {
			return nil
		}
		inside := 0
		for _, p := range g.snapshot().Clients {
			if p.Company == c.ID {
				inside++
				if empty {
					g.rcon(ctx, fmt.Sprintf("move %d %d", p.ID, spectator))
				}
			}
		}
		if inside > 0 && !empty {
			return errors.New("somebody joined the company")
		}
		if inside == 0 {
			if _, err := g.rcon(ctx, fmt.Sprintf("reset_company %d", c.ID)); err != nil {
				return err
			}
		}
		time.Sleep(700 * time.Millisecond)
	}
	if era, ok := r.srv.companyEra(c.ID); ok && era == c.Era {
		return errors.New("the company could not be removed")
	}
	return nil
}

/* ---- chat ---- */

// chat looks at a message of a player.
const warningsOption = "rule_warnings"

// warnsBefore is how many warnings come before the disconnection.
func (g *gameRules) warnsBefore(rule string) int {
	if rule == "flood" || rule == nameChanges {
		return 1
	}
	return int(g.num(rule))
}

// saveWarnings keeps the warnings over a restart and drops the forgotten ones. chatMu is held.
func (r *rules) saveWarnings(g *gameRules, now time.Time) {
	for k, w := range r.warned {
		if w.over(now, g.Rules[w.Rule].Forget) {
			delete(r.warned, k)
		}
	}
	b, err := json.Marshal(r.warned)
	if err == nil {
		err = r.srv.db.setOption(warningsOption, string(b))
	}
	if err != nil {
		log.Printf("rules: %v", err)
	}
}

func (r *rules) loadWarnings() {
	text, err := r.srv.db.option(warningsOption)
	if err != nil || text == "" {
		return
	}
	list := map[string]*warnings{}
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		log.Printf("rules: %v", err)
		return
	}
	for k, w := range list {
		if w != nil {
			r.warned[k] = w
		}
	}
}

// pardon forgets the warnings of a player, of everybody without a key.
func (r *rules) pardon(key, rule string) {
	g := r.current()
	r.chatMu.Lock()
	defer r.chatMu.Unlock()
	for k, w := range r.warned {
		if (key == "" || w.Who == key) && (rule == "" || w.Rule == rule) {
			delete(r.warned, k)
		}
	}
	for id := range r.penal.Strikes {
		if (key == "" || id == key) && (rule == "" || rule == banRule) {
			delete(r.penal.Strikes, id)
		}
	}
	r.saveWarnings(g, time.Now())
	r.savePenalties(g, time.Now())
	if rule == "" || rule == nameChanges {
		r.names.forget(key)
	}
}

// warningRules are the ones that count something for a player.
func warningRules() []string { return []string{"bad_words", "flood", teamNames, nameChanges, banRule} }

type shownWarning struct {
	Rule  string     `json:"rule"`
	Count int        `json:"count"`
	Of    int        `json:"of"`
	Until *time.Time `json:"until"` // nothing when they are never forgotten
}

// warningsNow lists the warnings that count, by the key of the player.
func (r *rules) warningsNow() map[string][]shownWarning {
	g, now, out := r.current(), time.Now(), map[string][]shownWarning{}
	r.chatMu.Lock()
	defer r.chatMu.Unlock()
	for _, w := range r.warned {
		forget := g.Rules[w.Rule].Forget
		if !g.on(w.Rule) || w.over(now, forget) {
			continue
		}
		of := g.warnsBefore(w.Rule)
		if of == 0 {
			continue
		}
		x := shownWarning{Rule: w.Rule, Count: min(w.Count, of), Of: of}
		if forget > 0 {
			t := w.Last.Add(time.Duration(forget) * time.Minute).UTC()
			x.Until = &t
		}
		out[w.Who] = append(out[w.Who], x)
	}
	if s := g.Rules[banRule]; s.On {
		for id, l := range r.penal.Strikes {
			if l = recentStrikes(l, s.Within, now); len(l) > 0 {
				// The number may have been lowered in the meantime, the next disconnection still decides.
				x := shownWarning{Rule: banRule, Count: max(0, min(len(l), int(s.Number)-1)), Of: int(s.Number)}
				if s.Within > 0 {
					t := l[0].AddDate(0, 0, int(s.Within)).UTC()
					x.Until = &t
				}
				out[id] = append(out[id], x)
			}
		}
	}
	for _, l := range out {
		slices.SortFunc(l, func(a, b shownWarning) int { return strings.Compare(b.Rule, a.Rule) })
	}
	return out
}

// count adds an offence of a player and tells how many there are or that it is one too many. chatMu is held.
func (r *rules) count(g *gameRules, c Client, rule string, now time.Time) (count int, over bool) {
	id := c.Key
	if id == "" {
		id = c.IP
	}
	key := rule + " " + id
	if r.warned[key] == nil {
		r.warned[key] = &warnings{Rule: rule, Who: id}
	}
	if over = r.warned[key].add(now, g.warnsBefore(rule), g.Rules[rule].Forget); over {
		delete(r.warned, key)
	} else {
		count = r.warned[key].Count
	}
	r.saveWarnings(g, now)
	return count, over
}

func (r *rules) chat(m ChatMessage) {
	g := r.current()
	if m.client <= 1 || m.Kind != "chat" && m.Kind != "team" && m.Kind != "private" || !g.on("bad_words") && !g.on("flood") {
		return
	}
	var who Client
	for _, c := range r.srv.game.snapshot().Clients {
		if c.ID == m.client {
			who = c
		}
	}
	if who.Web && who.ID != 0 && g.on("admin_preview") {
		r.previewChat(g, who, m.Text)
		return
	}
	if who.ID == 0 || who.Web || r.srv.free(who.Key) {
		return
	}
	now := time.Now()
	r.chatMu.Lock()
	recent := slices.DeleteFunc(r.spoke[who.ID], func(t time.Time) bool { return now.Sub(t) > 10*time.Second })
	recent = append(recent, now)
	flood := g.on("flood") && int64(len(recent)) > g.num("flood")
	if flood {
		recent = nil
	}
	r.spoke[who.ID] = recent
	bad := g.on("bad_words") && rude(m.Text, g.Rules["bad_words"].Words)
	rule := "bad_words"
	if !bad {
		rule = "flood"
	}
	allowed := g.warnsBefore(rule)
	over, count := false, 0
	if bad || flood {
		count, over = r.count(g, who, rule, now)
	}
	if len(r.spoke) > 1000 {
		clear(r.spoke)
	}
	r.chatMu.Unlock()
	if !bad && !flood {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		en, cs := "Please no rude words.", "Prosím bez sprostých slov."
		if !bad {
			en, cs = "Please do not flood the chat.", "Prosím nezahlcuj chat."
		}
		if over {
			r.punish(ctx, who, rule, en, cs)
			return
		}
		if count == allowed {
			en, cs = en+" Next time the server disconnects you.", cs+" Příště tě server odpojí."
		}
		of := fmt.Sprintf("%d/%d", count, allowed)
		r.tell(who.ID, en+" Warning "+of+".", cs+" Upozornění "+of+".")
		r.note("rule_warned", "%s: %s", rule, who.Name)
		r.srv.history.add("rule_warned", who, rule+" "+of)
	}()
}

/* ---- web interface ---- */

// Automatic messages that can take the rules over, and the words that belong to the last one.
var ruleMessages = []string{"player_first", "player_joined", "chat_word"}

// ruleMessage finds the automatic message of an event. For words in the chat it is the one about rules.
func (m *messages) ruleMessage(event string) *msgRule {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var first *msgRule
	for _, r := range m.rules {
		if r.Event != event {
			continue
		}
		c := *r
		c.Texts = slices.Clone(r.Texts)
		if event != "chat_word" || hasWord(strings.ToLower(strings.ReplaceAll(r.Words, ",", " ")), "!rules, !pravidla, rules, pravidla") {
			return &c
		}
		if first == nil && event != "chat_word" {
			first = &c
		}
	}
	return first
}

func usesRules(r *msgRule) bool {
	return slices.ContainsFunc(r.Texts, func(t string) bool { return strings.Contains(t, "{rules}") })
}

// use puts the rules into an automatic message or takes them out. The rest of its text stays.
func (r *rules) use(event string, on bool) error {
	m := &r.srv.messages
	msg := m.ruleMessage(event)
	if msg == nil {
		if !on {
			return nil
		}
		msg = &msgRule{ID: newID(), Event: event, Via: "chat", To: "player", Texts: []string{}, Days: []int{}, Delay: msgEventOf(event).Delay, Template: m.anyTemplate()}
		if event == "chat_word" {
			msg.Words = "!rules, !pravidla"
		}
	}
	welcome := map[string]string{"en": "Welcome to {server}, {player}!", "cs": "Vítej na {server}, {player}!", "both": "Vítej / Welcome, {player}!"}[r.current().Lang]
	switch {
	case on && event == "chat_word":
		if !usesRules(msg) {
			msg.Texts = []string{"{rules}"} // the old text was a list of rules too
		}
	case on:
		if len(msg.Texts) == 0 {
			msg.Texts = []string{welcome}
		}
		for i, t := range msg.Texts {
			if !strings.Contains(t, "{rules}") {
				msg.Texts[i] = t + "\n\n{rules}"
			}
		}
	default:
		for i, t := range msg.Texts {
			msg.Texts[i] = strings.TrimSpace(strings.ReplaceAll(t, "{rules}", ""))
		}
		if msg.Texts = slices.DeleteFunc(msg.Texts, func(t string) bool { return t == "" }); len(msg.Texts) == 0 {
			msg.Enabled = false
		}
	}
	if on {
		msg.Enabled = true
	}
	if err := msg.check(); err != nil {
		return err
	}
	if err := r.srv.db.saveMsgItem("message_rules", msg.ID, msg); err != nil {
		return err
	}
	r.srv.hub.broadcast("messages", nil)
	return m.reload()
}

func (m *messages) anyTemplate() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.templates) == 0 {
		return ""
	}
	return m.templates[0].ID
}

func (s *server) getRules(w http.ResponseWriter, r *http.Request, _ *Admin) {
	g := s.rules.current()
	type shown struct {
		*ruleDef
		ruleState
		Values   map[string]int64  `json:"options,omitempty"`
		Defs     []option          `json:"optionDefs,omitempty"`
		Useful   bool              `json:"useful"`
		Sentence map[string]string `json:"sentence"`
		Standard map[string]string `json:"standard"`
	}
	list := []shown{}
	for i := range ruleDefs {
		d := &ruleDefs[i]
		v := g.Rules[d.Key]
		plain := v
		plain.Text = ""
		x := shown{d, v, v.Options, d.Options, g.useful(d.Key), map[string]string{}, map[string]string{}}
		for _, l := range []string{"en", "cs"} {
			x.Sentence[l], x.Standard[l] = d.sentence(v, l), d.sentence(plain, l)
		}
		list = append(list, x)
	}
	snap := s.game.snapshot()
	owners := s.rules.ownersNow()
	around := s.rules.around(snap, owners)
	names := map[string]string{}
	for _, keys := range owners {
		if known, err := s.describeKeys(keys); err == nil {
			for _, k := range known {
				names[k.Key] = k.Name
			}
		}
	}
	type row struct {
		ID        int      `json:"id"`
		Owners    []string `json:"owners"`
		Idle      int64    `json:"idle"`
		Busy      bool     `json:"busy"`
		Protected bool     `json:"protected"`
		Rule      string   `json:"rule"`
		In        int64    `json:"in"`
	}
	firms := []row{}
	for _, c := range snap.Companies {
		a, ok := around[c.ID]
		if !ok {
			continue
		}
		x := row{ID: c.ID, Owners: []string{}, Idle: a.idle, Busy: a.busy, Protected: a.protected}
		x.Rule, x.In = g.next(a)
		for _, k := range owners[c.ID] {
			n := names[k]
			if n == "" {
				n = k[:min(8, len(k))] + "…"
			}
			x.Owners = append(x.Owners, n)
		}
		firms = append(firms, x)
	}
	uses := []map[string]any{}
	for _, e := range ruleMessages {
		m := s.messages.ruleMessage(e)
		uses = append(uses, map[string]any{"event": e, "on": m != nil && m.Enabled && usesRules(m)})
	}
	done, err := s.db.auditOf(rulesName, 30)
	if err != nil {
		oops(w, err)
		return
	}
	reply(w, map[string]any{"contest": s.rules.contest.shown(snap), "map": s.rules.plannedMap(), "life": s.rules.mapSince(), "no_save": s.noMapSave(g), "lang": g.Lang, "rules": list, "own": g.Own, "text": g.text(), "companies": firms, "uses": uses, "log": done})
}

func (s *server) postRules(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action, Key, Lang, Event string
		Rule                     ruleState
		Own                      []ownRule
		Company                  int
		On                       bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.rules.saving.Lock()
	defer s.rules.saving.Unlock()
	b, _ := json.Marshal(s.rules.current())
	g, err := parseRules(string(b))
	if err != nil {
		oops(w, err)
		return
	}
	switch in.Action {
	case "rule":
		if ruleDefOf(in.Key) == nil {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		g.Rules[in.Key] = in.Rule
	case "own":
		g.Own = in.Own
	case "lang":
		g.Lang = in.Lang
	case "use":
		if !slices.Contains(ruleMessages, in.Event) {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		if err := s.rules.use(in.Event, in.On); err != nil {
			messageFail(w, err)
			return
		}
		s.log(a, "message_rule", "%s: {rules} %v", in.Event, in.On)
		reply(w, map[string]bool{"ok": true})
		return
	case "protect":
		era, ok := s.companyEra(in.Company)
		if !ok {
			fail(w, http.StatusNotFound, "no_company")
			return
		}
		s.rules.change(openCompany{in.Company, era}, func(l *companyLife) { l.Protected = in.On })
		s.log(a, "rule_protect", "company %d: %v", in.Company, in.On)
		reply(w, map[string]bool{"ok": true})
		return
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	err = g.check()
	if year := g.opt(mapRule, "year"); err == nil && g.on(mapRule) && g.Rules[mapRule].From == "" && year > 0 && s.startingYear() >= year {
		err = codeError("rules_map_year")
	}
	if err == nil && in.Action == "rule" && in.Key == mapRule && in.Rule.On && s.noMapSave(g) {
		err = codeError("no_such_save")
	}
	if err != nil {
		messageFail(w, err)
		return
	}
	b, _ = json.Marshal(g)
	if err := s.db.setOption(rulesOption, string(b)); err != nil {
		oops(w, err)
		return
	}
	s.rules.mu.Lock()
	s.rules.set = g
	s.rules.mu.Unlock()
	what := in.Key
	if in.Action != "rule" {
		what = in.Action
	} else {
		what += map[bool]string{true: ": on", false: ": off"}[in.Rule.On]
	}
	s.log(a, "rules", "%s", what)
	s.hub.broadcast("rules", nil)
	reply(w, map[string]bool{"ok": true})
}
