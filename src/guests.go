package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
)

// What players hear when they come, and places for regular players.

type guests struct {
	met map[uint32]bool // only for the loop

	mu     sync.Mutex
	hinted map[uint32]bool // who knows how to write to the server only
}

// noPlace turns away somebody who would take a place kept for regular players.
func (r *rules) noPlace(ctx context.Context, g *gameRules, s Snapshot, c Client) bool {
	if !g.on("reserved") || r.srv.free(c.Key) {
		return false
	}
	places := r.limit(ctx, "network.max_clients", 25)
	if len(s.Clients) <= max(1, places-int(g.num("reserved"))) {
		return false
	}
	owners, err := r.permanentKeys(ctx)
	if err != nil {
		log.Printf("rules: %v", err)
		return false
	}
	if owned(owners, c.Key, 0) > 0 {
		return false
	}
	var seconds int64
	if err := r.srv.db.db.QueryRow(`SELECT IFNULL(SUM(TIMESTAMPDIFF(SECOND,started,IFNULL(ended,seen))),0) FROM visits WHERE pubkey=?`, c.Key).Scan(&seconds); err != nil {
		log.Printf("rules: %v", err)
		return false
	}
	if seconds >= g.opt("reserved", "hours")*3600 {
		return false
	}
	r.kick(ctx, c, "reserved", "The last places are kept for regular players. Please try again later.", "Poslední místa jsou pro stálé hráče. Zkus to prosím později.")
	return true
}

// ownerNotice tells an owner how close a company was to being opened or deleted.
func (r *rules) ownerNotice(g *gameRules, s Snapshot, c Client) {
	if !g.on("owner_notice") {
		return
	}
	owners := r.ownersNow()
	if owners == nil {
		var err error
		if owners, err = r.permanentKeys(context.Background()); err != nil {
			return
		}
	}
	for _, f := range s.Companies {
		if f.Open || !slices.Contains(owners[f.ID], c.Key) {
			continue // whoever comes back to an open company hears about it anyway
		}
		a := awayCompany{value: f.Value, vehicles: int((&seenCompany{Company: f}).vehicles()), safe: slices.Contains(f.Powers, "safe")}
		r.mu.RLock()
		if l := r.life[eraKey(s, f)]; l != nil {
			a.idle, a.protected = l.Idle, l.Protected
		}
		r.mu.RUnlock()
		if en, cs := g.noticeFor(f.Name, a); en != "" {
			r.tell(c.ID, en, cs)
		}
	}
}

func (g *gameRules) noticeFor(name string, a awayCompany) (en, cs string) {
	rule, in := g.next(a)
	if rule == "" || a.idle < 600 || in > g.num("owner_notice")*secondsInDay {
		return "", ""
	}
	left := func(lang string) string {
		if in >= 2*secondsInDay {
			return amount(in/secondsInDay, "days", lang, false)
		}
		if in >= 3600 {
			return amount(in/3600, "hours", lang, false)
		}
		return amount(max(1, in/60), "minutes", lang, false)
	}
	doing, bude := "would have been deleted", "by se smazala"
	if rule == "away_open" {
		doing, bude = "would have opened to everyone", "by se otevřela všem"
	}
	en = fmt.Sprintf("Welcome back! Your company %s %s in %s. Now the time starts again.", name, doing, left("en"))
	cs = fmt.Sprintf("Vítej zpátky! Tvá firma %s %s za %s. Teď se čas počítá znovu.", name, bude, left("cs"))
	if rule == "empty_delete" {
		en += " Buy a vehicle, companies without vehicles are deleted soon."
		cs += " Kup nějaké vozidlo, firmy bez vozidel se brzy mažou."
	}
	return en, cs
}

// hintPrivate explains how to write a command so that nobody else can read it.
func (r *rules) hintPrivate(id uint32, cmd string, more bool) {
	if !r.current().on("private_commands") || r.command(cmd) || cmd == "!help" {
		return
	}
	secret := more && (cmd == "!join" || cmd == "!password")
	r.guests.mu.Lock()
	known := r.guests.hinted[id]
	if r.guests.hinted == nil || len(r.guests.hinted) > 1000 {
		r.guests.hinted = map[uint32]bool{}
	}
	r.guests.hinted[id] = true
	r.guests.mu.Unlock()
	if known && !secret {
		return
	}
	en, cs := "Everyone could read this command. Press Ctrl+Shift+Enter to write to the server only.", "Tenhle příkaz viděli všichni. Jen serveru píšeš přes Ctrl+Shift+Enter."
	if secret {
		en += " Change the password: !password NEW NEW"
		cs += " Heslo změň: !password NOVÉ NOVÉ"
	}
	r.tell(id, en, cs)
}

// previewChat shows an administrator in a browser what a player would hear.
func (r *rules) previewChat(g *gameRules, c Client, text string) {
	if strings.HasPrefix(text, "!") || !g.on("bad_words") || !rude(text, g.Rules["bad_words"].Words) {
		return
	}
	en, cs := "Please no rude words. A player would get", "Prosím bez sprostých slov. Hráč by dostal"
	if n := g.warnsBefore("bad_words"); n > 0 {
		en, cs = fmt.Sprintf("%s warning 1/%d.", en, n), fmt.Sprintf("%s upozornění 1/%d.", cs, n)
	} else {
		en, cs = en+" disconnected.", cs+" odpojení."
	}
	r.tell(c.ID, en+" Nothing happens to administrators.", cs+" Správcům se nic nestane.")
}

// preview sends the welcome also to administrators in the live game.
func (w *watcher) preview(s Snapshot, fresh bool, fire func(happened)) {
	g, now := w.m.srv.rules.current(), map[uint32]bool{}
	on := g != nil && g.on("admin_preview")
	for _, c := range s.Clients {
		if !c.Web || !c.joined {
			continue
		}
		now[c.ID] = true
		if w.web[c.ID] || !on || fresh {
			continue
		}
		event := "player_first"
		w.m.mu.RLock()
		for _, r := range w.m.rules {
			if r.Enabled && r.Event == "player_joined" && r.To == "player" {
				event = "player_joined"
			}
		}
		w.m.mu.RUnlock()
		fire(happened{event: event, vars: map[string]string{"player": c.Name}, client: c.ID, company: c.Company, match: func(r *msgRule) bool { return r.To == "player" }})
	}
	w.web = now
}

/* ---- commands of players ---- */

func (r *rules) command(cmd string) bool {
	g := r.current()
	switch cmd {
	case "!votekick":
		return g.on("vote_kick")
	case "!votepause":
		return g.on("vote_pause")
	case "!yes", "!no", "!ano", "!ne":
		return g.on("vote_kick") || g.on("vote_pause")
	case "!contest", "!soutez", "!soutěž":
		return g.on(contestRule)
	}
	return false
}

func (r *rules) commandHelp() (out []string) {
	g := r.current()
	if g.on("vote_kick") {
		out = append(out, r.said("!votekick NAME: vote somebody out", "!votekick JMÉNO: hlasování o vyhození")...)
	}
	if g.on("vote_pause") {
		out = append(out, r.said("!votepause: vote for a pause", "!votepause: hlasování o pauze")...)
	}
	if g.on(contestRule) {
		out = append(out, r.said("!contest: who leads the contest", "!soutez: kdo vede v soutěži")...)
	}
	return out
}

func (r *rules) runCommand(ctx context.Context, who Client, cmd, rest string) []string {
	switch cmd {
	case "!votekick":
		return r.answerTo(r.startVote(ctx, "vote_kick", who, rest))
	case "!votepause":
		return r.answerTo(r.startVote(ctx, "vote_pause", who, ""))
	case "!yes", "!ano":
		return r.answerTo(r.castVote(ctx, who, true))
	case "!no", "!ne":
		return r.answerTo(r.castVote(ctx, who, false))
	}
	return r.contest.lines(r, time.Now())
}

func (r *rules) answerTo(en, cs string) []string {
	if en == "" {
		return nil
	}
	return r.said(en, cs)
}
