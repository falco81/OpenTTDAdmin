package main

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"
)

// The rule about players who change their name all the time. Only changes of the players themselves
// count, also those made by leaving and coming back under another name.

const nameChanges = "name_changes"

const changesMinutes = 10

var renameCommand = regexp.MustCompile(`^client_name (\d+) "?(.*?)"?$`)

type nameHistory struct {
	name string // the last one the player chose
	at   []time.Time
	last time.Time
}

type nameWatch struct {
	mu     sync.Mutex
	own    map[string]*nameHistory // by player
	seen   map[uint32]bool         // clients whose name on joining was looked at
	served map[uint32]string       // names that the server gave
}

// given remembers a name that the server or an administrator gives to a client.
func (w *nameWatch) given(cmd string, bare func(string) string) {
	m := renameCommand.FindStringSubmatch(cmd)
	if m == nil {
		return
	}
	id, _ := strconv.ParseUint(m[1], 10, 32)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.served == nil {
		w.served = map[uint32]string{}
	}
	w.served[uint32(id)] = bare(m[2])
}

// change notes the name of a client and tells whether the player has changed it more often than allowed.
func (w *nameWatch) change(c Client, name string, joined bool, now time.Time, window time.Duration, allowed int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.own == nil {
		w.own, w.seen = map[string]*nameHistory{}, map[uint32]bool{}
	}
	if joined && w.seen[c.ID] {
		return false
	}
	w.seen[c.ID] = true
	if name == "" || name == w.served[c.ID] {
		return false
	}
	who := c.Key
	if who == "" {
		who = fmt.Sprintf("client %d", c.ID)
	}
	h := w.own[who]
	if h == nil {
		h = &nameHistory{}
		w.own[who] = h
	}
	h.last = now
	old := h.name
	if h.name = name; old == "" && joined || old == name {
		return false
	}
	h.at = slices.DeleteFunc(h.at, func(t time.Time) bool { return now.Sub(t) >= window })
	h.at = append(h.at, now)
	return len(h.at) > allowed
}

func (w *nameWatch) byServer(id uint32, name string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	given, ok := w.served[id]
	return ok && given == name
}

// forget lets a player start from the beginning, or everybody.
func (w *nameWatch) forget(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for k, h := range w.own {
		if key == "" || k == key {
			h.at = nil
		}
	}
}

// tidy forgets clients that are gone and players who have not been here for a day.
func (w *nameWatch) tidy(here map[uint32]bool, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.seen {
		if !here[id] {
			delete(w.seen, id)
		}
	}
	for id := range w.served {
		if !here[id] {
			delete(w.served, id)
		}
	}
	for k, h := range w.own {
		if now.Sub(h.last) > 24*time.Hour {
			delete(w.own, k)
		}
	}
}

// nameSeen looks at a name that a player has now. joined is for the first look at a client.
func (r *rules) nameSeen(c Client, name string, joined bool) {
	g, now := r.current(), time.Now()
	s := g.Rules[nameChanges]
	often := r.names.change(c, name, joined, now, time.Duration(s.Window)*time.Minute, int(s.Number))
	if !often || !s.On || c.Web || r.srv.free(c.Key) {
		return
	}
	r.chatMu.Lock()
	count, over := r.count(g, c, nameChanges, now)
	r.chatMu.Unlock()
	c.Name = name
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		en, cs := "Please do not change your name so often.", "Neměň si prosím tak často jméno."
		if over {
			r.punish(ctx, c, nameChanges, en, cs)
			return
		}
		of := fmt.Sprintf("%d/%d", count, g.warnsBefore(nameChanges))
		r.tell(c.ID, en+" Next time the server disconnects you. Warning "+of+".", cs+" Příště tě server odpojí. Upozornění "+of+".")
		r.note("rule_warned", "%s: %s", nameChanges, c.Name)
		r.srv.history.add("rule_warned", c, nameChanges+" "+of)
	}()
}
