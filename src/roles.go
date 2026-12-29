package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Roles of players. They belong to the key of a player, so nobody gets them by using the same name.
//
//	admin      the console of the game server without its password, commands in the chat, no rules
//	moderator  commands in the chat, no rules
//	trusted    the rules about players and the chat do not apply
//
// Administrators add roles of their own. Every role may have powers in the game, see powers.go.
const (
	roleAdmin     = "admin"
	roleModerator = "moderator"
	roleTrusted   = "trusted"
)

const (
	rolesOption = "roles"
	ownRoles    = 20 // at most
)

// roleDef describes a role. Name and About are empty for the ones that are always there.
type roleDef struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	About    string   `json:"about"`
	Free     bool     `json:"free"`     // the rules for players and the chat do not apply
	Commands bool     `json:"commands"` // !kick and others in the chat
	Powers   []string `json:"powers"`
}

type roles struct {
	mu   sync.RWMutex
	keys map[string]string
	own  map[string]map[string]bool // powers set for single players
	defs map[string]*roleDef
	list []string // the order of defs
	edit sync.Mutex
}

func standardRoles() []*roleDef {
	return []*roleDef{{ID: roleAdmin, Free: true, Commands: true, Powers: []string{}}, {ID: roleModerator, Free: true, Commands: true, Powers: []string{}}, {ID: roleTrusted, Free: true, Powers: []string{}}}
}

func (r *roles) use(all []*roleDef) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.defs, r.list = map[string]*roleDef{}, nil
	for _, d := range all {
		r.defs[d.ID], r.list = d, append(r.list, d.ID)
	}
}

func (r *roles) all() []*roleDef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []*roleDef{}
	for _, id := range r.list {
		d := *r.defs[id]
		out = append(out, &d)
	}
	return out
}

func (r *roles) get(id string) *roleDef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.defs[id]
}

// loadRoleDefs reads the roles themselves. The standard ones only remember their powers.
func (s *server) loadRoleDefs() error {
	all := standardRoles()
	text, err := s.db.option(rolesOption)
	if err != nil {
		return err
	}
	saved := []*roleDef{}
	if text != "" {
		if err := json.Unmarshal([]byte(text), &saved); err != nil {
			log.Printf("roles: %v", err)
		}
	}
	for _, d := range saved {
		if d == nil || d.ID == "" {
			continue
		}
		d.Powers = tidyPowers(d.Powers)
		if i := slices.IndexFunc(all, func(x *roleDef) bool { return x.ID == d.ID }); i >= 0 {
			all[i].Powers = d.Powers
		} else {
			all = append(all, d)
		}
	}
	s.roles.use(all)
	return nil
}

// free tells whether the rules for players leave somebody alone.
func (s *server) free(key string) bool {
	d := s.roles.get(s.roleOf(key))
	return d != nil && d.Free
}

func (s *server) mayCommand(key string) bool {
	d := s.roles.get(s.roleOf(key))
	return d != nil && d.Commands
}

// postRoleDef creates, changes or deletes a role.
func (s *server) postRoleDef(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		roleDef
		Action string
	}
	if !readJSON(w, r, &in) {
		return
	}
	s.roles.edit.Lock()
	defer s.roles.edit.Unlock()
	all := s.roles.all()
	at := slices.IndexFunc(all, func(d *roleDef) bool { return d.ID == in.ID })
	standard := slices.ContainsFunc(standardRoles(), func(d *roleDef) bool { return d.ID == in.ID })
	if at < 0 && (in.ID != "" || in.Action != "save") || standard && in.Action != "save" || in.Action != "save" && in.Action != "delete" {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	said := in.ID
	if in.Action == "delete" {
		said = all[at].Name
		if _, err := s.db.db.Exec(`UPDATE players SET role='' WHERE role=?`, in.ID); err != nil {
			oops(w, err)
			return
		}
		all = slices.Delete(all, at, at+1)
	} else if d := in.roleDef; standard {
		all[at].Powers = tidyPowers(d.Powers)
	} else {
		d.Name, d.About, d.Powers = cleanText(d.Name), cleanText(d.About), tidyPowers(d.Powers)
		if n := utf8.RuneCountInString(d.Name); n < 1 || n > 30 || utf8.RuneCountInString(d.About) > 200 {
			fail(w, http.StatusBadRequest, "role_name")
			return
		}
		taken := []string{"admin", "server admin", "správce serveru", "moderator", "moderátor", "trusted player", "důvěryhodný hráč"}
		for _, x := range all {
			if x.ID != d.ID && x.Name != "" {
				taken = append(taken, strings.ToLower(x.Name))
			}
		}
		if slices.Contains(taken, strings.ToLower(d.Name)) {
			fail(w, http.StatusConflict, "role_taken")
			return
		}
		if said = d.Name; at >= 0 {
			all[at] = &d
		} else if len(all)-len(standardRoles()) >= ownRoles {
			fail(w, http.StatusConflict, "role_many")
			return
		} else {
			b := make([]byte, 6)
			rand.Read(b)
			d.ID = "r" + hex.EncodeToString(b)
			in.ID = d.ID
			all = append(all, &d)
		}
	}
	b, err := json.Marshal(all)
	if err == nil {
		err = s.db.setOption(rolesOption, string(b))
	}
	if err == nil {
		s.roles.use(all)
		err = s.loadRoles()
	}
	if err == nil && in.Action == "delete" {
		err = s.setBadge(in.ID, "", true)
	}
	if err != nil {
		oops(w, err)
		return
	}
	s.log(a, "role_"+in.Action, "%s", said)
	s.hub.broadcast("history", nil)
	reply(w, map[string]string{"id": in.ID})
}

func (s *server) loadRoles() error {
	rows, err := s.db.db.Query(`SELECT pubkey,role,powers FROM players WHERE role<>'' OR powers<>''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	keys, own := map[string]string{}, map[string]map[string]bool{}
	for rows.Next() {
		var k, r, p string
		if err := rows.Scan(&k, &r, &p); err != nil {
			return err
		}
		if r != "" {
			keys[k] = r
		}
		if p != "" {
			own[k] = readPowers(p)
		}
	}
	s.roles.mu.Lock()
	s.roles.keys, s.roles.own = keys, own
	s.roles.mu.Unlock()
	return rows.Err()
}

func readPowers(text string) map[string]bool {
	out := map[string]bool{}
	if text != "" && json.Unmarshal([]byte(text), &out) != nil {
		out = map[string]bool{}
	}
	return out
}

func (s *server) roleOf(key string) string {
	s.roles.mu.RLock()
	defer s.roles.mu.RUnlock()
	return s.roles.keys[key]
}

// giveConsole makes sure that the game knows the keys of its administrators.
func (s *server) giveConsole(ctx context.Context) {
	s.roles.mu.RLock()
	keys := []string{}
	for k, r := range s.roles.keys {
		if r == roleAdmin {
			keys = append(keys, k)
		}
	}
	s.roles.mu.RUnlock()
	for _, k := range keys {
		if _, err := s.game.rcon(ctx, "authorized_key add rcon "+k); err != nil {
			log.Printf("roles: %v", err)
			return
		}
	}
}

func (s *server) postRole(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct{ Key, Role string }
	if !readJSON(w, r, &in) {
		return
	}
	in.Key = strings.ToUpper(in.Key)
	if in.Key == noKey || !validKey(in.Key) || in.Role != "" && s.roles.get(in.Role) == nil {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	old := s.roleOf(in.Key)
	// The console is given and taken by the game. Without it the role would say something untrue.
	if (old == roleAdmin) != (in.Role == roleAdmin) {
		cmd := "remove"
		if in.Role == roleAdmin {
			cmd = "add"
		}
		if _, err := s.game.rcon(r.Context(), "authorized_key "+cmd+" rcon "+in.Key); err != nil {
			fail(w, http.StatusConflict, "offline")
			return
		}
		s.game.rcon(r.Context(), "saveconfig")
	}
	name := s.db.playerName(in.Key)
	if _, err := s.db.db.Exec(`INSERT INTO players (pubkey,name,seen,role) VALUES (?,?,?,?) ON DUPLICATE KEY UPDATE role=VALUES(role)`, in.Key, name, time.Now().UTC(), in.Role); err != nil {
		oops(w, err)
		return
	}
	if err := s.loadRoles(); err != nil {
		oops(w, err)
		return
	}
	d := s.roles.get(in.Role)
	title := in.Role
	if d == nil {
		title = "–"
	} else if d.Name != "" {
		title = d.Name
	}
	s.log(a, "player_role", "%s: %s", name, title)
	for _, c := range s.game.snapshot().Clients {
		if c.Key != in.Key || d == nil || in.Role == old || in.Role == roleTrusted {
			continue
		}
		said := map[string]string{roleAdmin: "You are now an administrator of this server.", roleModerator: "You are now a moderator of this server."}[in.Role]
		if said == "" {
			said = "Your role on this server is now: " + d.Name + "."
		}
		if d.Commands {
			said += " Write !help to the server."
		}
		s.game.tell(c.ID, said)
	}
	s.hub.broadcast("history", nil)
	reply(w, map[string]bool{"ok": true})
}

/* ---- commands in the chat ---- */

var staffCommands = []string{"!kick", "!ban", "!pause", "!unpause"}

var staffHelp = []string{"For the team: !kick NAME REASON, !ban NAME REASON, !pause, !unpause"}

// findPlayer splits "name reason", where the name may contain spaces. A number is the number of a client.
func findPlayer(text string, list []Client) (who Client, reason string, ok bool) {
	text = strings.TrimSpace(text)
	low := strings.ToLower(text)
	for _, c := range list {
		n := strings.ToLower(c.Name)
		if len(n) > len(strings.ToLower(who.Name)) && (low == n || strings.HasPrefix(low, n+" ")) {
			who, ok = c, true
		}
	}
	if ok {
		// Counted in letters, small and capital ones may differ in size.
		r := []rune(text)
		return who, strings.TrimSpace(string(r[min(len(r), utf8.RuneCountInString(who.Name)):])), true
	}
	number, rest, _ := strings.Cut(strings.TrimPrefix(text, "#"), " ")
	if id, err := strconv.Atoi(number); err == nil {
		for _, c := range list {
			if int(c.ID) == id {
				return c, strings.TrimSpace(rest), true
			}
		}
	}
	return Client{}, "", false
}

func (s *server) runStaffCommand(ctx context.Context, who Client, cmd, rest string) []string {
	if !s.mayCommand(who.Key) {
		return []string{"You may not do this."}
	}
	const broken = "This does not work right now."
	switch cmd {
	case "!pause", "!unpause":
		if cmd == "!pause" {
			s.messages.beforePause(ctx)
		}
		if _, err := s.game.rcon(ctx, cmd[1:]); err != nil {
			return []string{broken}
		}
	default:
		c, reason, ok := findPlayer(s.badges.bare(rest), s.game.snapshot().Clients)
		if !ok {
			return []string{"There is no such player. Write the whole name or # and the number of the client."}
		}
		if c.ID == who.ID || c.Web || s.roleOf(c.Key) == roleAdmin || s.mayCommand(c.Key) && s.roleOf(who.Key) != roleAdmin {
			return []string{"You may not do this to " + c.Name + "."}
		}
		line := fmt.Sprintf("%s %d", cmd[1:], c.ID)
		if reason != "" {
			line += " " + quote(reason)
		}
		if _, err := s.game.rcon(ctx, line); err != nil {
			return []string{broken}
		}
	}
	s.db.addAudit(who.Name, "staff_command", strings.TrimSpace(cmd+" "+rest))
	return []string{"Done."}
}
