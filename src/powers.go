package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Powers make the game easier for a player. OpenTTD knows no powers of players, so the company in which
// the player is right now has them, and the game script of OpenTTDAdmin carries them out.
//
//	money    the account of the company is always full
//	safe     no bankruptcy, and the rules neither open nor delete the company, also while its owner is away
//	towns    all towns like the company
//	engines  vehicles of all years can be bought
//	ads      stations keep good ratings thanks to free advertising
var powerNames = []string{"money", "safe", "towns", "engines", "ads"}

// helpedTime is how long the figures of a company may still show the money it had.
const helpedTime = 20 * time.Minute

type powers struct {
	mu     sync.RWMutex
	now    map[int][]string     // by company
	helped map[string]time.Time // when a company last had an advantage
}

// tidyPowers puts powers in their order and leaves out what is not one.
func tidyPowers(list []string) []string {
	return slices.DeleteFunc(slices.Clone(powerNames), func(p string) bool { return !slices.Contains(list, p) })
}

// powersOf is what a player has: the role, and over it what was set for the player.
func (s *server) powersOf(key string) []string {
	if key == "" {
		return []string{}
	}
	s.roles.mu.RLock()
	defer s.roles.mu.RUnlock()
	own, out := s.roles.own[key], []string{}
	has := []string{}
	if d := s.roles.defs[s.roles.keys[key]]; d != nil {
		has = d.Powers
	}
	for _, p := range powerNames {
		if on, set := own[p]; on || !set && slices.Contains(has, p) {
			out = append(out, p)
		}
	}
	return out
}

// anyPower tells whether somebody may have a power at all.
func (s *server) anyPower(name string) bool {
	s.roles.mu.RLock()
	defer s.roles.mu.RUnlock()
	for _, r := range s.roles.keys {
		if d := s.roles.defs[r]; d != nil && slices.Contains(d.Powers, name) {
			return true
		}
	}
	for _, own := range s.roles.own {
		if own[name] {
			return true
		}
	}
	return false
}

// companyPowers finds the powers of all companies. Owners matter only for the safety of their company.
func companyPowers(s Snapshot, owners map[int][]string, of func(key string) []string) map[int][]string {
	out := map[int][]string{}
	for _, c := range s.Companies {
		if c.AI {
			continue
		}
		list := []string{}
		for _, p := range s.Clients {
			if p.Company == c.ID {
				list = append(list, of(p.Key)...)
			}
		}
		for _, k := range owners[c.ID] {
			if slices.Contains(of(k), "safe") {
				list = append(list, "safe")
			}
		}
		if list = tidyPowers(list); len(list) > 0 {
			out[c.ID] = list
		}
	}
	return out
}

// powersNow is asked for every state that is shown. helped is true when the figures of the company are not
// only its own work.
func (p *powers) of(id int, era string) (list []string, helped bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	list = p.now[id]
	if list == nil {
		list = []string{}
	}
	at, ok := p.helped[fmt.Sprintf("%d/%s", id, era)]
	return list, ok && time.Since(at) < helpedTime
}

const powersEvery = 30 * time.Second // the script forgets powers after minutes of silence

// watchPowers tells the game script which companies have powers.
func (s *server) watchPowers(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	sent, at, loads, asked := "", time.Time{}, -1, time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		snap := s.game.snapshot()
		if !snap.Game.Connected {
			loads = -1
			continue
		}
		if loads != snap.Game.Loads {
			loads, sent, at, asked = snap.Game.Loads, "-", time.Time{}, time.Time{}
		}
		owners := map[int][]string{}
		if s.anyPower("safe") {
			if time.Since(asked) > time.Minute {
				asked = time.Now()
				if _, err := s.rules.permanentKeys(ctx); err != nil {
					log.Printf("powers: %v", err)
				}
			}
			owners = s.rules.ownersNow()
		}
		now := companyPowers(snap, owners, s.powersOf)
		s.powers.set(snap, now)
		type row struct {
			C int      `json:"c"`
			P []string `json:"p"`
		}
		list := []row{}
		for _, c := range snap.Companies {
			if p := now[c.ID]; p != nil {
				list = append(list, row{c.ID, p})
			}
		}
		b, _ := json.Marshal(list)
		if text := string(b); text != sent {
			s.game.publish()
		} else if len(list) == 0 || time.Since(at) < powersEvery {
			continue
		}
		if !snap.Game.Powers || snap.Game.Paused {
			continue
		}
		if _, err := s.script(ctx, 0, "powers", map[string]any{"list": list}); err != nil {
			log.Printf("powers: %v", err)
			continue
		}
		sent, at = string(b), time.Now()
	}
}

func (p *powers) set(s Snapshot, now map[int][]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.now = now
	if p.helped == nil {
		p.helped = map[string]time.Time{}
	}
	for _, c := range s.Companies {
		if slices.ContainsFunc(now[c.ID], func(x string) bool { return x != "safe" }) && s.Game.Powers {
			p.helped[fmt.Sprintf("%d/%d/%d", c.ID, s.Game.Seed, c.Founded)] = time.Now()
		}
	}
	for k, t := range p.helped {
		if time.Since(t) > helpedTime {
			delete(p.helped, k)
		}
	}
}

// postPowers sets what one player has regardless of the role. What is left out goes by the role.
func (s *server) postPowers(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Key    string
		Powers map[string]bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Key = strings.ToUpper(in.Key)
	bad := in.Key == noKey || !validKey(in.Key)
	for p := range in.Powers {
		bad = bad || !slices.Contains(powerNames, p)
	}
	if bad {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	text := ""
	if len(in.Powers) > 0 {
		b, _ := json.Marshal(in.Powers)
		text = string(b)
	}
	name := s.db.playerName(in.Key)
	_, err := s.db.db.Exec(`INSERT INTO players (pubkey,name,seen,powers) VALUES (?,?,?,?) ON DUPLICATE KEY UPDATE powers=VALUES(powers)`, in.Key, name, time.Now().UTC(), text)
	if err = errors.Join(err, s.loadRoles()); err != nil {
		oops(w, err)
		return
	}
	said := []string{}
	for _, p := range powerNames {
		if on, ok := in.Powers[p]; ok {
			said = append(said, p+" "+map[bool]string{true: "on", false: "off"}[on])
		}
	}
	if len(said) == 0 {
		said = append(said, "–")
	}
	s.log(a, "player_powers", "%s: %s", name, strings.Join(said, ", "))
	s.hub.broadcast("history", nil)
	reply(w, map[string]bool{"ok": true})
}
