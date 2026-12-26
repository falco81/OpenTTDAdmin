package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Who is disconnected by the chosen rules again and again gets banned, and is let in again
// when the time is up. The ban belongs to the key and, when nobody else would suffer, to the address.

const (
	banRule    = "auto_ban"
	bansOption = "rule_bans"
	banDays    = 30
	withinDays = 30
)

// offences are the rules that disconnect players.
var offences = []struct{ key, english, czech string }{
	{"bad_words", "rude words", "sprostá slova"},
	{"flood", "flooding the chat", "zahlcování chatu"},
	{"real_name", "the name Player", "jméno Player"},
	{teamNames, "names like the server team", "jména podobná správcům"},
	{nameChanges, "changing the name too often", "časté změny jména"},
	{"spectators", "only watching", "pouhé přihlížení"},
}

// counted lists the offences that lead to a ban now.
func (g *gameRules) counted() []string {
	return slices.DeleteFunc(slices.Clone(g.Rules[banRule].Counts), func(k string) bool { return !g.on(k) })
}

func offenceNames(keys []string, lang string) string {
	names, or := []string{}, " or "
	if lang == "cs" {
		or = " nebo "
	}
	for _, o := range offences {
		if !slices.Contains(keys, o.key) {
			continue
		} else if lang == "cs" {
			names = append(names, o.czech)
		} else {
			names = append(names, o.english)
		}
	}
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + or + names[n-1]
	}
	return strings.Join(names, "")
}

type autoBan struct {
	Key     string     `json:"key"`
	Name    string     `json:"name"`
	IP      string     `json:"ip"`
	Address bool       `json:"address"` // the game bans the address too
	Rule    string     `json:"rule"`
	From    time.Time  `json:"from"`
	Until   *time.Time `json:"until"` // nothing for good
}

type penalties struct {
	Strikes map[string][]time.Time `json:"strikes"` // disconnections by rules, by key or address
	Bans    []*autoBan             `json:"bans"`
}

func idOf(c Client) string {
	if c.Key != "" {
		return c.Key
	}
	return c.IP
}

func (b *autoBan) id() string { return idOf(Client{Key: b.Key, IP: b.IP}) }

// strike notes a disconnection and returns a ban when it was the last straw.
func (p *penalties) strike(c Client, rule string, s ruleState, now time.Time) *autoBan {
	id := idOf(c)
	list := append(recentStrikes(p.Strikes[id], s.Within, now), now)
	if int64(len(list)) < s.Number {
		p.Strikes[id] = list
		return nil
	}
	delete(p.Strikes, id)
	b := &autoBan{Key: c.Key, Name: c.Name, IP: c.IP, Rule: rule, From: now.UTC()}
	if s.Length > 0 {
		t := now.AddDate(0, 0, int(s.Length)).UTC()
		b.Until = &t
	}
	p.Bans = append(slices.DeleteFunc(p.Bans, func(x *autoBan) bool { return x.id() == id }), b)
	return b
}

func recentStrikes(list []time.Time, days int64, now time.Time) []time.Time {
	out := []time.Time{}
	for _, t := range list {
		if days <= 0 || now.Sub(t) < time.Duration(days)*24*time.Hour {
			out = append(out, t)
		}
	}
	return out
}

func (b *autoBan) words() (en, cs string) {
	if b.Until == nil {
		return "You are banned from this server.", "Na tomhle serveru máš ban."
	}
	t := b.Until.Local()
	return "You are banned until " + t.Format("2006-01-02 15:04") + ".", "Máš ban do " + t.Format("2. 1. 2006 15:04") + "."
}

// savePenalties is called with chatMu held.
func (r *rules) savePenalties(g *gameRules, now time.Time) {
	for id, l := range r.penal.Strikes {
		if l = recentStrikes(l, g.Rules[banRule].Within, now); len(l) == 0 {
			delete(r.penal.Strikes, id)
		} else {
			r.penal.Strikes[id] = l
		}
	}
	b, err := json.Marshal(r.penal)
	if err == nil {
		err = r.srv.db.setOption(bansOption, string(b))
	}
	if err != nil {
		log.Printf("rules: %v", err)
	}
}

func (r *rules) loadPenalties() {
	p := penalties{}
	if text, err := r.srv.db.option(bansOption); err == nil && text != "" {
		if err := json.Unmarshal([]byte(text), &p); err != nil {
			log.Printf("rules: %v", err)
		}
	}
	if p.Strikes == nil {
		p.Strikes = map[string][]time.Time{}
	}
	p.Bans = slices.DeleteFunc(p.Bans, func(b *autoBan) bool { return b == nil })
	r.penal = p
}

// punish disconnects somebody who did not listen, and bans them when it happens too often.
func (r *rules) punish(ctx context.Context, c Client, rule, en, cs string) {
	g, now := r.current(), time.Now()
	if !g.on(banRule) || !slices.Contains(g.Rules[banRule].Counts, rule) {
		r.kick(ctx, c, rule, en, cs)
		return
	}
	// The ban of an address hits everybody behind it.
	alone := true
	for _, o := range r.srv.game.snapshot().Clients {
		if o.ID != c.ID && o.IP == c.IP {
			alone = false
		}
	}
	ip, err := netip.ParseAddr(c.IP)
	r.chatMu.Lock()
	b := r.penal.strike(c, rule, g.Rules[banRule], now)
	if b != nil {
		r.turned = c.ID // leaves now, no need to be turned away once more
		b.Address = err == nil && !ip.IsLoopback() && (alone || c.Key == "")
	}
	r.savePenalties(g, now)
	r.chatMu.Unlock()
	if b == nil {
		r.kick(ctx, c, rule, en, cs)
		return
	}
	en, cs = b.words()
	r.kick(ctx, c, rule, en, cs)
	if b.Address {
		if _, err := r.srv.game.rcon(ctx, "ban "+c.IP); err != nil {
			log.Printf("rules: %v", err)
		}
	}
	until := "∞"
	if b.Until != nil {
		until = b.Until.Local().Format("2006-01-02 15:04")
	}
	r.note("rule_ban", "%s: %s", c.Name, until)
	r.srv.history.store(ChatMessage{Kind: "rule_ban", Author: c.Name, Text: until, visit: r.srv.history.lastVisit(c.Key, c.IP)})
}

// keepOut disconnects a banned player who came back from another address.
func (r *rules) keepOut(ctx context.Context, c Client) {
	if c.Web || c.Key == "" || r.srv.roleOf(c.Key) != "" {
		return
	}
	r.chatMu.Lock()
	var ban *autoBan
	for _, b := range r.penal.Bans {
		if b.Key == c.Key && (b.Until == nil || time.Now().Before(*b.Until)) {
			ban = b
		}
	}
	if r.turned == c.ID {
		ban = nil // the game tells about a new player more than once
	} else if ban != nil {
		r.turned = c.ID
	}
	r.chatMu.Unlock()
	if ban != nil {
		en, cs := ban.words()
		r.kick(ctx, c, banRule, en, cs)
	}
}

// release ends bans whose time is up.
func (r *rules) release(ctx context.Context, now time.Time) {
	r.lift(ctx, func(b *autoBan) bool { return b.Until != nil && !now.Before(*b.Until) })
}

// lift ends the bans that match. Bans stay when the game cannot be told.
func (r *rules) lift(ctx context.Context, which func(*autoBan) bool) {
	r.chatMu.Lock()
	list := []*autoBan{}
	for _, b := range r.penal.Bans {
		if which(b) {
			list = append(list, b)
		}
	}
	r.chatMu.Unlock()
	for _, b := range list {
		if b.Address {
			if _, err := r.srv.game.rcon(ctx, "unban "+b.IP); err != nil {
				log.Printf("rules: %v", err)
				continue
			}
		}
		r.chatMu.Lock()
		r.penal.Bans = slices.DeleteFunc(r.penal.Bans, func(x *autoBan) bool { return x == b })
		r.savePenalties(r.current(), time.Now())
		r.chatMu.Unlock()
		r.note("rule_unban", "%s", b.Name)
		r.srv.hub.broadcast("history", nil)
	}
}

func (r *rules) bansNow() []autoBan {
	r.chatMu.Lock()
	defer r.chatMu.Unlock()
	out := []autoBan{}
	for _, b := range r.penal.Bans {
		out = append(out, *b)
	}
	return out
}

// bannedAddress finds an address in the list of the game by its number.
func (s *server) bannedAddress(ctx context.Context, index string) string {
	out, err := s.game.rcon(ctx, "banlist")
	if err != nil {
		return ""
	}
	for _, l := range out {
		if n, ip, ok := strings.Cut(strings.TrimSpace(l), ") "); ok && n == index {
			return strings.TrimSpace(ip)
		}
	}
	return ""
}

// lastVisit finds the visit that has just ended.
func (h *history) lastVisit(key, ip string) (id int64) {
	if err := h.srv.db.db.QueryRow(`SELECT id FROM visits WHERE pubkey=? AND ip=? ORDER BY id DESC LIMIT 1`, key, ip).Scan(&id); err != nil {
		log.Printf("history: %v", err)
	}
	return id
}

// banLength puts the length of a ban into words.
func banLength(days int64, lang string) string {
	if days <= 0 {
		return map[bool]string{true: "navždy", false: "for good"}[lang == "cs"]
	}
	return fmt.Sprintf(map[bool]string{true: "na %s", false: "for %s"}[lang == "cs"], amount(days, "days", lang, false))
}
