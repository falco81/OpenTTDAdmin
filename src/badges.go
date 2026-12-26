package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The game has no place for icons of its own in the list of players and takes pictures out of names,
// but the server may rename a player. A role is shown by a tag in front of the name. The rest of the
// application only sees the name without it.

const badgesOption = "role_tags"

// validTag begins with a sign, so that no part of an ordinary name is taken for a tag. The signs are
// those that the font of the game has.
var validTag = regexp.MustCompile(`^[!#$%&'()*+,\-./:;<=>?@\[\]^_{|}~©®¤§¶«»№°·™€£‹›][!#$%&'()*+,\-./:;<=>?@\[\]^_{|}~©®¤§¶«»№°·™€£‹›\p{Latin}0-9]{0,11}$`)

type badges struct {
	mu   sync.RWMutex
	Tags map[string]string `json:"tags"` // by role, empty for none
	Old  []string          `json:"old"`  // used before, still taken from names
}

func standardBadges() map[string]string {
	return map[string]string{roleAdmin: "[Admin]", roleModerator: "[Mod]", roleTrusted: "[VIP]"}
}

func (b *badges) tag(role string) string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.Tags[role]
}

func (b *badges) all() map[string]string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := map[string]string{}
	for k, v := range b.Tags {
		out[k] = v
	}
	return out
}

// bare takes the tags from the beginning of a name.
func (b *badges) bare(raw string) string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	name := cleanText(raw)
	for again := true; again; {
		again = false
		for _, tag := range append(slices.Clone(b.Old), b.Tags[roleAdmin], b.Tags[roleModerator], b.Tags[roleTrusted]) {
			if tag == "" || len(name) < len(tag) || !strings.EqualFold(name[:len(tag)], tag) {
				continue
			}
			if rest := strings.TrimSpace(name[len(tag):]); rest != "" {
				name, again = rest, true
			}
		}
	}
	return name
}

func taggedName(name, tag string) string {
	if tag == "" {
		return name
	}
	return tag + " " + name
}

func (s *server) loadBadges() {
	b := &s.badges
	b.Tags = standardBadges()
	text, err := s.db.option(badgesOption)
	if err != nil || text == "" {
		return
	}
	saved := struct {
		Tags map[string]string
		Old  []string
	}{}
	if err := json.Unmarshal([]byte(text), &saved); err != nil {
		log.Printf("roles: %v", err)
		return
	}
	for role := range b.Tags {
		if t, ok := saved.Tags[role]; ok && (t == "" || validTag.MatchString(t)) {
			b.Tags[role] = t
		}
	}
	b.Old = saved.Old
}

func (s *server) postBadges(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct{ Role, Tag string }
	if !readJSON(w, r, &in) {
		return
	}
	in.Tag = strings.TrimSpace(in.Tag)
	if _, ok := standardBadges()[in.Role]; !ok {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	if in.Tag != "" && !validTag.MatchString(in.Tag) {
		fail(w, http.StatusBadRequest, "role_tag")
		return
	}
	b := &s.badges
	b.mu.Lock()
	old := b.Tags[in.Role]
	b.Old = slices.DeleteFunc(b.Old, func(t string) bool { return t == old })
	if old != "" {
		b.Old = append(b.Old, old)
	}
	b.Old = b.Old[max(0, len(b.Old)-20):]
	b.Tags[in.Role] = in.Tag
	text, err := json.Marshal(map[string]any{"tags": b.Tags, "old": b.Old})
	b.mu.Unlock()
	if err == nil {
		err = s.db.setOption(badgesOption, string(text))
	}
	if err != nil {
		oops(w, err)
		return
	}
	s.log(a, "role_tag", "%s: %s", in.Role, in.Tag)
	s.hub.broadcast("history", nil)
	reply(w, map[string]bool{"ok": true})
}

const (
	renamesAtMost = 5
	renamesTime   = 10 * time.Minute
)

// renamed counts how often the server renamed a client. Something that never fits, like a name that
// somebody else has, must not go on for ever.
type renamed map[uint32][]time.Time

func (r renamed) may(id uint32, now time.Time) bool {
	r[id] = slices.DeleteFunc(r[id], func(t time.Time) bool { return now.Sub(t) > renamesTime })
	if len(r[id]) >= renamesAtMost {
		return false
	}
	r[id] = append(r[id], now)
	return true
}

// watchBadges keeps the names in the game. Players rename themselves and join again, and nobody
// without a role may put such a tag in front of the name.
func (s *server) watchBadges(ctx context.Context) {
	done := renamed{}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		here := map[uint32]bool{}
		for _, c := range s.game.snapshot().Clients {
			here[c.ID] = true
			if c.Key == "" || c.Name == "" {
				continue // the role is not known yet
			}
			want := taggedName(c.Name, s.badges.tag(s.roleOf(c.Key)))
			if want == c.raw || !done.may(c.ID, time.Now()) {
				continue
			}
			if _, err := s.game.rcon(ctx, fmt.Sprintf("client_name %d %s", c.ID, quote(want))); err != nil {
				log.Printf("roles: %v", err)
			}
		}
		for id := range done {
			if !here[id] {
				delete(done, id)
			}
		}
	}
}
