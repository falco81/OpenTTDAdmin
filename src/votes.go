package main

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// Votes of players: to disconnect somebody or to pause the game.

const votePauseOption = "vote_pause_until"

// A few friends or one person with several games must not be able to throw others out. So one address has
// one voice, only players who were here for a while before the vote have one, the number of voices needed
// never sinks once the vote has begun, and three have to agree about a disconnection in any case.
const leastToKick = 3

type ballot struct {
	rule   string
	target Client
	resume bool // the vote ends a pause
	ends   time.Time
	who    map[string]bool // the voices that count, fixed at the start
	need   int
	voices map[string]bool // yes or no
}

type votes struct {
	mu     sync.Mutex
	open   *ballot
	last   map[string]time.Time // when a voice last started a vote or threw somebody out
	spared map[string]time.Time // players whom a vote has kept, and until when nobody can try again
	loaded bool
	until  time.Time // the end of a pause that players voted for
}

// voiceOf is the same for everybody at one address.
func voiceOf(c Client) string {
	ip, err := netip.ParseAddr(c.IP)
	if err != nil {
		return idOf(c)
	}
	if ip = ip.Unmap(); ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.String()
		}
	}
	return ip.String()
}

// voters are the voices that count. here says how long a player has been on the server.
func voters(s Snapshot, b *ballot, here func(Client) time.Duration, stay time.Duration) map[string]bool {
	out := map[string]bool{}
	for _, c := range people(s) {
		if c.joined && (b.rule != "vote_kick" || voiceOf(c) != voiceOf(b.target)) && (stay == 0 || here(c) >= stay) {
			out[voiceOf(c)] = true
		}
	}
	return out
}

func needed(rule string, all int, percent int64) int {
	need := max(1, (all*int(percent)+99)/100)
	if rule == "vote_kick" {
		need = max(leastToKick, all/2+1, need)
	}
	return need
}

// count says how many are for it and whether the vote is decided. Who has left has no voice any more.
func (b *ballot) count(s Snapshot) (yes int, passed, failed bool) {
	left := map[string]bool{}
	for _, c := range people(s) {
		if v := voiceOf(c); b.who[v] {
			left[v] = true
		}
	}
	no := 0
	for v, said := range b.voices {
		if left[v] && said {
			yes++
		} else if left[v] {
			no++
		}
	}
	return yes, yes >= b.need, len(left)-no < b.need
}

// stayed says how long a player has been on the server.
func (r *rules) stayed(c Client) time.Duration {
	var seconds int64
	if err := r.srv.db.db.QueryRow(`SELECT TIMESTAMPDIFF(SECOND,started,UTC_TIMESTAMP()) FROM visits WHERE id=?`, r.srv.history.visitOf(c)).Scan(&seconds); err != nil {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func (r *rules) startVote(ctx context.Context, rule string, who Client, name string) (en, cs string) {
	g, s, now := r.current(), r.srv.game.snapshot(), time.Now()
	b := &ballot{rule: rule, ends: now.Add(time.Duration(g.opt(rule, "time")) * time.Second), voices: map[string]bool{voiceOf(who): true}}
	if who.Web {
		return "Votes are for players. You have the buttons on the web.", "Hlasování je pro hráče. Ty máš tlačítka na webu."
	}
	if rule == "vote_kick" {
		c, _, ok := findPlayer(r.srv.badges.bare(name), s.Clients)
		if !ok {
			return "There is no such player. Write !votekick and the whole name, or # and the number of the client.", "Takový hráč tu není. Napiš !votekick a celé jméno, nebo # a číslo klienta."
		}
		if c.ID == who.ID || c.Web || r.srv.roleOf(c.Key) != "" {
			return "You cannot vote about " + c.Name + ".", "O hráči " + c.Name + " hlasovat nejde."
		}
		if voiceOf(c) == voiceOf(who) {
			return "You cannot vote about a player from your own address.", "O hráči ze své vlastní adresy hlasovat nemůžeš."
		}
		b.target = c
	}
	stay := time.Duration(g.opt(rule, "stay")) * time.Minute
	b.who = voters(s, b, r.stayed, stay)
	b.need = needed(rule, len(b.who), g.num(rule))
	r.votes.mu.Lock()
	b.resume = rule == "vote_pause" && !r.votes.until.IsZero()
	last, wait := r.votes.last[voiceOf(who)], time.Duration(g.opt(rule, "wait"))*time.Minute
	refusedEn, refusedCs := "", ""
	switch {
	case r.votes.open != nil:
		refusedEn, refusedCs = "Another vote is running: !yes or !no.", "Právě se hlasuje o něčem jiném: !ano nebo !ne."
	case rule == "vote_pause" && s.Game.Manual && !b.resume:
		refusedEn, refusedCs = "The server has paused the game.", "Hru pozastavil server."
	case !b.who[voiceOf(who)]:
		refusedEn, refusedCs = "You have to be here for "+amount(g.opt(rule, "stay"), "minutes", "en", false)+" before you can vote.", "Hlasovat můžeš, až tu budeš "+amount(g.opt(rule, "stay"), "minutes", "cs", false)+"."
	case now.Before(r.votes.spared[idOf(b.target)]) && rule == "vote_kick":
		refusedEn, refusedCs = "There was a vote about "+b.target.Name+" a while ago. Try it later or tell an administrator.", "O hráči "+b.target.Name+" se nedávno hlasovalo. Zkus to později nebo to řekni správci."
	case len(b.who) < int(g.opt(rule, "voters")):
		n := g.opt(rule, "voters")
		refusedEn, refusedCs = fmt.Sprintf("Too few players who can vote, at least %d are needed.", n), fmt.Sprintf("Je tu málo hráčů, kteří můžou hlasovat, je potřeba aspoň %d.", n)
	case !b.resume && now.Sub(last) < wait:
		left := int64((wait - now.Sub(last)).Minutes()) + 1
		refusedEn, refusedCs = "You can start another vote in "+amount(left, "minutes", "en", false)+".", "Další hlasování můžeš začít za "+amount(left, "minutes", "cs", false)+"."
	}
	if refusedEn == "" {
		if r.votes.last == nil || len(r.votes.last) > 1000 {
			r.votes.last = map[string]time.Time{}
		}
		r.votes.last[voiceOf(who)], r.votes.open = now, b
	}
	r.votes.mu.Unlock()
	if refusedEn != "" {
		return refusedEn, refusedCs
	}
	what, oCem := r.subject(b)
	seconds := g.opt(rule, "time")
	r.sayAll(fmt.Sprintf("%s wants to %s. Write !yes or !no within %d s, %d for it are needed.", who.Name, what, seconds, b.need),
		fmt.Sprintf("%s navrhuje %s. Napiš !ano nebo !ne do %d s, pro musí být aspoň %d.", who.Name, oCem, seconds, b.need))
	r.note("rule_vote", "%s → %s", who.Name, b.about())
	r.decide(ctx, time.Now())
	return "", ""
}

// about is the short form for the record, the same in every language.
func (b *ballot) about() string {
	switch {
	case b.rule == "vote_kick":
		return b.target.Name
	case b.resume:
		return "▶"
	}
	return "⏸"
}

func (r *rules) subject(b *ballot) (en, cs string) {
	switch {
	case b.rule == "vote_kick":
		return "vote out " + b.target.Name, "vyhodit hráče " + b.target.Name
	case b.resume:
		return "continue the game", "pokračovat ve hře"
	}
	return "pause the game", "pozastavit hru"
}

func (r *rules) castVote(ctx context.Context, who Client, yes bool) (en, cs string) {
	s := r.srv.game.snapshot()
	r.votes.mu.Lock()
	b := r.votes.open
	allowed := b != nil && !who.Web && b.who[voiceOf(who)]
	n, need := 0, 0
	if allowed {
		b.voices[voiceOf(who)] = yes
		need = b.need
		n, _, _ = b.count(s)
	}
	r.votes.mu.Unlock()
	if b == nil {
		return "There is no vote now.", "Teď se o ničem nehlasuje."
	}
	if !allowed {
		return "You have no voice in this vote. Only players who were here before it have one.", "V tomhle hlasování hlas nemáš. Mají ho jen hráči, kteří tu byli už dřív."
	}
	r.decide(ctx, time.Now())
	return fmt.Sprintf("Counted. For it: %d of %d needed.", n, need), fmt.Sprintf("Započteno. Pro: %d z potřebných %d.", n, need)
}

// decide ends a vote when its result is known or its time is up.
func (r *rules) decide(ctx context.Context, now time.Time) {
	g, s := r.current(), r.srv.game.snapshot()
	r.votes.mu.Lock()
	b := r.votes.open
	if b == nil {
		r.votes.mu.Unlock()
		return
	}
	yes, passed, failed := b.count(s)
	need := b.need
	gone := b.rule == "vote_kick" && !hasClient(s, b.target.ID)
	off := !g.on(b.rule)
	if !passed && !failed && !gone && !off && now.Before(b.ends) {
		r.votes.mu.Unlock()
		return
	}
	r.votes.open = nil
	if b.rule == "vote_kick" && !off && !gone {
		if passed { // the same players cannot go on with the next one at once
			for v, said := range b.voices {
				if said {
					r.votes.last[v] = now
				}
			}
		} else {
			if r.votes.spared == nil || len(r.votes.spared) > 1000 {
				r.votes.spared = map[string]time.Time{}
			}
			r.votes.spared[idOf(b.target)] = now.Add(time.Duration(g.opt(b.rule, "spare")) * time.Minute)
		}
	}
	r.votes.mu.Unlock()
	what, oCem := r.subject(b)
	if off {
		return
	}
	if gone {
		r.sayAll(b.target.Name+" has left, the vote is over.", b.target.Name+" už tu není, hlasování končí.")
		return
	}
	if !passed {
		r.sayAll(fmt.Sprintf("The vote to %s did not pass (%d of %d).", what, yes, need), fmt.Sprintf("Hlasování neprošlo: %s (%d z %d).", oCem, yes, need))
		r.note("rule_vote", "%s ✗ %d/%d", b.about(), yes, need)
		return
	}
	r.note("rule_vote", "%s ✓ %d/%d", b.about(), yes, need)
	if b.rule == "vote_kick" {
		r.voteOut(ctx, g, b.target)
		return
	}
	r.votePause(ctx, !b.resume, time.Duration(g.opt(b.rule, "length"))*time.Minute)
}

func hasClient(s Snapshot, id uint32) bool {
	for _, c := range s.Clients {
		if c.ID == id {
			return true
		}
	}
	return false
}

// voteOut disconnects a player and keeps the key away for a while.
func (r *rules) voteOut(ctx context.Context, g *gameRules, c Client) {
	en, cs := "The other players voted you out.", "Ostatní hráči hlasovali pro tvé odpojení."
	if away := g.opt("vote_kick", "away"); away > 0 && c.Key != "" {
		until := time.Now().Add(time.Duration(away) * time.Minute).UTC()
		r.chatMu.Lock()
		longer := false
		for _, b := range r.penal.Bans {
			longer = longer || b.Key == c.Key && (b.Until == nil || b.Until.After(until))
		}
		if !longer {
			r.turned = c.ID
			r.penal.Bans = append(r.penal.Bans, &autoBan{Key: c.Key, Name: c.Name, IP: c.IP, Rule: "vote_kick", From: time.Now().UTC(), Until: &until})
			r.savePenalties(g, time.Now())
		}
		r.chatMu.Unlock()
		en += " Come back in " + amount(away, "minutes", "en", false) + "."
		cs += " Vrať se za " + amount(away, "minutes", "cs", false) + "."
	}
	r.sayAll("The vote passed: "+c.Name+" has to go.", "Hlasování prošlo: "+c.Name+" musí odejít.")
	r.kick(ctx, c, "vote_kick", en, cs)
}

func (r *rules) votePause(ctx context.Context, on bool, length time.Duration) {
	until := time.Time{}
	if on {
		until = time.Now().Add(length)
		n := int64(length.Minutes())
		r.sayAll("The vote passed. The game stops for "+amount(n, "minutes", "en", false)+" at most, !votepause again to continue sooner.",
			"Hlasování prošlo. Hra stojí nejdéle "+amount(n, "minutes", "cs", false)+", dřív pokračuje po dalším !votepause.")
		r.srv.messages.beforePause(ctx)
	}
	if _, err := r.srv.game.rcon(ctx, map[bool]string{true: "pause", false: "unpause"}[on]); err != nil {
		log.Printf("rules: %v", err)
		return
	}
	r.srv.game.setPaused(on, true)
	r.votes.mu.Lock()
	r.votes.until = until
	r.votes.mu.Unlock()
	r.saveVotePause(until)
	if !on {
		r.sayAll("The game goes on.", "Hra pokračuje.")
	}
}

func (r *rules) saveVotePause(until time.Time) {
	v := ""
	if !until.IsZero() {
		v = strconv.FormatInt(until.Unix(), 10)
	}
	if err := r.srv.db.setOption(votePauseOption, v); err != nil {
		log.Printf("rules: %v", err)
	}
}

// look ends votes and pauses whose time is up.
func (v *votes) look(ctx context.Context, r *rules, s Snapshot, now time.Time) {
	v.mu.Lock()
	if !v.loaded {
		v.loaded = true
		if text, err := r.srv.db.option(votePauseOption); err == nil && text != "" {
			if n, err := strconv.ParseInt(text, 10, 64); err == nil {
				v.until = time.Unix(n, 0)
			}
		}
	}
	until := v.until
	resumed := !until.IsZero() && !s.Game.Paused // by an administrator
	if resumed {
		v.until = time.Time{}
	}
	v.mu.Unlock()
	if resumed {
		r.saveVotePause(time.Time{})
	} else if !until.IsZero() && now.After(until) {
		r.votePause(ctx, false, 0)
	}
	r.decide(ctx, now)
}
