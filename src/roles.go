package main

import (
	"context"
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
const (
	roleAdmin     = "admin"
	roleModerator = "moderator"
	roleTrusted   = "trusted"
)

type roles struct {
	mu   sync.RWMutex
	keys map[string]string
}

func (s *server) loadRoles() error {
	rows, err := s.db.db.Query(`SELECT pubkey,role FROM players WHERE role<>''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	keys := map[string]string{}
	for rows.Next() {
		var k, r string
		if err := rows.Scan(&k, &r); err != nil {
			return err
		}
		keys[k] = r
	}
	s.roles.mu.Lock()
	s.roles.keys = keys
	s.roles.mu.Unlock()
	return rows.Err()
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
	if in.Key == noKey || !validKey(in.Key) || !slices.Contains([]string{"", roleAdmin, roleModerator, roleTrusted}, in.Role) {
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
	s.log(a, "player_role", "%s: %s", name, map[bool]string{true: "–", false: in.Role}[in.Role == ""])
	for _, c := range s.game.snapshot().Clients {
		if c.Key == in.Key && in.Role != "" && in.Role != old && in.Role != roleTrusted {
			s.game.tell(c.ID, "You are now "+map[string]string{roleAdmin: "an administrator", roleModerator: "a moderator"}[in.Role]+" of this server. Write !help to the server.")
		}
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
	s.history.add("command", who, strings.TrimSpace(cmd+" "+rest))
	role := s.roleOf(who.Key)
	if role != roleAdmin && role != roleModerator {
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
		c, reason, ok := findPlayer(rest, s.game.snapshot().Clients)
		if !ok {
			return []string{"There is no such player. Write the whole name or # and the number of the client."}
		}
		other := s.roleOf(c.Key)
		if c.ID == who.ID || c.Web || other == roleAdmin || other == roleModerator && role != roleAdmin {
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
