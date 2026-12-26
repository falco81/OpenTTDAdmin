package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The history of players: who was here, when, from which address and what they wrote. A visit lasts
// from the connection to its end. Every line of the chat belongs to a visit, and a visit to a key.
//
// The game passes on what is written to everybody and to the server. What players write to one
// another or inside of a company stays between them.

const (
	historyOption = "history_days" // 0 keeps everything
	noKey         = "-"            // stands for visits that ended before the key was known
	visitsAtOnce  = 15
)

type visit struct {
	id      int64
	ip, key string
}

type history struct {
	srv *server

	mu    sync.Mutex
	here  map[uint32]*visit
	loads int
	since time.Time
	ready bool // visits left open by the last run are closed
	beat  time.Time
}

// visitOf returns the visit of a connected player and starts it when it is new.
func (h *history) visitOf(c Client) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.visitLocked(c)
}

func (h *history) visitLocked(c Client) int64 {
	if v := h.here[c.ID]; v != nil && (c.IP == "" || v.ip == c.IP) && (c.Key == "" || v.key == "" || v.key == c.Key) {
		return v.id
	}
	if c.IP == "" {
		return 0
	}
	h.closeLocked(c.ID, "", false)
	db, now := h.srv.db.db, time.Now().UTC()
	v := &visit{ip: c.IP, key: c.Key}
	// After a restart of the web interface the player is still in the same visit.
	if !h.ready {
		var name string
		err := db.QueryRow(`SELECT id,pubkey,name FROM visits WHERE ended IS NULL AND client=? AND ip=? ORDER BY id DESC LIMIT 1`, c.ID, c.IP).Scan(&v.id, &v.key, &name)
		if err == nil && name == c.Name {
			h.here[c.ID] = v
			return v.id
		}
		v.key = c.Key
	}
	r, err := db.Exec(`INSERT INTO visits (client,pubkey,name,ip,web,started,seen,reason) VALUES (?,?,?,?,?,?,?,'')`, c.ID, c.Key, c.Name, c.IP, c.Web, now, now)
	if err != nil {
		log.Printf("history: %v", err)
		return 0
	}
	v.id, _ = r.LastInsertId()
	h.here[c.ID] = v
	return v.id
}

// identify adds the key and the latest name of a player to the visit.
func (h *history) identify(c Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.visitLocked(c)
	if id == 0 {
		return
	}
	if c.Key != "" {
		h.here[c.ID].key = c.Key
	}
	if _, err := h.srv.db.db.Exec(`UPDATE visits SET pubkey=IF(?='',pubkey,?),name=? WHERE id=?`, c.Key, c.Key, c.Name, id); err != nil {
		log.Printf("history: %v", err)
	}
}

func (h *history) closeLocked(client uint32, reason string, now bool) {
	v := h.here[client]
	if v == nil {
		return
	}
	delete(h.here, client)
	end := "seen"
	if now {
		end = "UTC_TIMESTAMP(3)"
	}
	if _, err := h.srv.db.db.Exec(`UPDATE visits SET ended=`+end+`,reason=? WHERE id=? AND ended IS NULL`, reason, v.id); err != nil {
		log.Printf("history: %v", err)
	}
}

// line finds the visit a line of the chat belongs to. Leaving ends it.
func (h *history) line(m *ChatMessage) {
	if m.client <= 1 {
		return
	}
	if m.Kind == "leave" {
		h.mu.Lock()
		defer h.mu.Unlock()
		if v := h.here[m.client]; v != nil {
			m.visit = v.id
			h.closeLocked(m.client, m.Text, true)
		}
		return
	}
	for _, c := range h.srv.game.snapshot().Clients {
		if c.ID == m.client {
			m.visit = h.visitOf(c)
		}
	}
}

// add notes something the server has done to a player.
func (h *history) add(kind string, c Client, text string) {
	m := ChatMessage{Kind: kind, Author: c.Name, Company: c.Company, Text: text, client: c.ID}
	h.line(&m)
	h.store(m)
}

func (h *history) store(m ChatMessage) {
	if err := h.srv.db.addChat(&m); err != nil {
		log.Printf("chat history: %v", err)
	}
	h.srv.hub.broadcast("chat", m)
}

func (h *history) watch(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			h.look(h.srv.game.snapshot(), now)
		}
	}
}

// look ends the visits of players who disappeared without a word, for example with the game server.
func (h *history) look(s Snapshot, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !s.Game.Connected {
		h.since = time.Time{}
		return
	}
	if h.since.IsZero() || h.loads != s.Game.Loads {
		h.since, h.loads = now, s.Game.Loads
	}
	if now.Sub(h.since) < 15*time.Second {
		return // the list of players arrives in pieces
	}
	there := map[uint32]bool{}
	for _, c := range s.Clients {
		there[c.ID] = true
		h.visitLocked(c)
	}
	for id := range h.here {
		if !there[id] {
			h.closeLocked(id, "gone", false)
		}
	}
	db := h.srv.db.db
	if !h.ready {
		ids, args := idList(h.here)
		if _, err := db.Exec(`UPDATE visits SET ended=seen,reason='gone' WHERE ended IS NULL AND id NOT IN (`+ids+`)`, args...); err != nil {
			log.Printf("history: %v", err)
			return
		}
		h.ready = true
	}
	if len(h.here) > 0 && now.Sub(h.beat) >= 30*time.Second {
		h.beat = now
		ids, args := idList(h.here)
		db.Exec(`UPDATE visits SET seen=UTC_TIMESTAMP(3) WHERE id IN (`+ids+`)`, args...)
	}
}

func idList(here map[uint32]*visit) (string, []any) {
	marks, args := []string{"0"}, []any{}
	for _, v := range here {
		marks, args = append(marks, "?"), append(args, v.id)
	}
	return strings.Join(marks, ","), args
}

// again starts new visits for players who are here although their visits were deleted.
func (h *history) again(gone func(*visit) bool) {
	h.mu.Lock()
	for id, v := range h.here {
		if gone(v) {
			delete(h.here, id)
		}
	}
	h.mu.Unlock()
	for _, c := range h.srv.game.snapshot().Clients {
		h.visitOf(c)
	}
}

func (s *store) historyDays() int {
	v, err := s.option(historyOption)
	n, bad := strconv.Atoi(v)
	if err != nil || bad != nil || n < 0 {
		return 365
	}
	return n
}

// forgetOld deletes the history that is older than the administrator wants.
func (s *store) forgetOld() error {
	days := s.historyDays()
	if days == 0 {
		return nil
	}
	old := time.Now().UTC().AddDate(0, 0, -days)
	if _, err := s.db.Exec(`DELETE FROM chat WHERE time<?`, old); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM visits WHERE ended<?`, old)
	return err
}

/* ---- web interface ---- */

type pastPlayer struct {
	Key     string    `json:"key"`
	Name    string    `json:"name"`
	Names   []string  `json:"names"`
	IP      string    `json:"ip"`
	IPs     []string  `json:"ips"`
	Visits  int       `json:"visits"`
	Seconds int64     `json:"seconds"`
	Lines   int       `json:"lines"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Note    string    `json:"note"`
	Role    string    `json:"role"`
	Web     bool      `json:"web"`

	Warnings []shownWarning `json:"warnings"`
}

const spoken = `('chat','team','private')`

func (s *store) pastPlayers() ([]*pastPlayer, error) {
	list, byKey := []*pastPlayer{}, map[string]*pastPlayer{}
	get := func(key string) *pastPlayer {
		if key == "" {
			key = noKey
		}
		p := byKey[key]
		if p == nil {
			p = &pastPlayer{Key: key, Names: []string{}, IPs: []string{}}
			byKey[key] = p
			list = append(list, p)
		}
		return p
	}
	each := func(query string, f func(*sql.Rows) error) error {
		rows, err := s.db.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := f(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err := each(`SELECT pubkey,COUNT(*),MIN(started),MAX(IFNULL(ended,seen)),SUM(TIMESTAMPDIFF(SECOND,started,IFNULL(ended,seen))),MIN(web) FROM visits GROUP BY pubkey`, func(r *sql.Rows) error {
		var key string
		var x pastPlayer
		if err := r.Scan(&key, &x.Visits, &x.First, &x.Last, &x.Seconds, &x.Web); err != nil {
			return err
		}
		p := get(key)
		p.Visits, p.First, p.Last, p.Seconds, p.Web = x.Visits, x.First, x.Last, x.Seconds, x.Web
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Newest first, so that the first name and address are the current ones.
	err = each(`SELECT pubkey,name,ip FROM visits GROUP BY pubkey,name,ip ORDER BY MAX(id) DESC`, func(r *sql.Rows) error {
		var key, name, ip string
		if err := r.Scan(&key, &name, &ip); err != nil {
			return err
		}
		p := get(key)
		if p.Name == "" {
			p.Name, p.IP = name, ip
		}
		if !slices.Contains(p.Names, name) {
			p.Names = append(p.Names, name)
		}
		if !slices.Contains(p.IPs, ip) {
			p.IPs = append(p.IPs, ip)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = each(`SELECT v.pubkey,COUNT(*) FROM chat c JOIN visits v ON v.id=c.visit WHERE c.kind IN `+spoken+` GROUP BY v.pubkey`, func(r *sql.Rows) error {
		var key string
		var n int
		if err := r.Scan(&key, &n); err != nil {
			return err
		}
		get(key).Lines = n
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Players from before the history are known by name only.
	err = each(`SELECT pubkey,name,seen,note,role FROM players`, func(r *sql.Rows) error {
		var key, name, note, role string
		var seen time.Time
		if err := r.Scan(&key, &name, &seen, &note, &role); err != nil {
			return err
		}
		p := get(key)
		if p.Note, p.Role = note, role; p.Visits == 0 {
			p.Name, p.Names, p.First, p.Last = name, []string{name}, seen, seen
		}
		return nil
	})
	slices.SortFunc(list, func(a, b *pastPlayer) int { return b.Last.Compare(a.Last) })
	return list, err
}

type pastVisit struct {
	ID     int64         `json:"id"`
	Name   string        `json:"name"`
	IP     string        `json:"ip"`
	Web    bool          `json:"web"`
	Start  time.Time     `json:"start"`
	End    *time.Time    `json:"end"`
	Reason string        `json:"reason"`
	Lines  []ChatMessage `json:"lines"`
}

func ownKey(key string) string {
	if key == noKey {
		return ""
	}
	return key
}

// pastVisits returns visits of a player before the given one, newest first. A limit of 0 means all.
func (s *store) pastVisits(key string, before int64, limit int) ([]*pastVisit, error) {
	if before <= 0 {
		before = 1 << 62
	}
	if limit <= 0 {
		limit = 1 << 30
	}
	rows, err := s.db.Query(`SELECT id,name,ip,web,started,ended,reason FROM visits WHERE pubkey=? AND id<? ORDER BY id DESC LIMIT ?`, ownKey(key), before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, byID := []*pastVisit{}, map[int64]*pastVisit{}
	for rows.Next() {
		v := &pastVisit{Lines: []ChatMessage{}}
		if err := rows.Scan(&v.ID, &v.Name, &v.IP, &v.Web, &v.Start, &v.End, &v.Reason); err != nil {
			return nil, err
		}
		out, byID[v.ID] = append(out, v), v
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	lines, err := s.db.Query(`SELECT c.id,c.time,c.kind,c.author,c.company,c.text,c.visit FROM chat c JOIN visits v ON v.id=c.visit WHERE v.pubkey=? AND v.id BETWEEN ? AND ? ORDER BY c.id`, ownKey(key), out[len(out)-1].ID, out[0].ID)
	if err != nil {
		return nil, err
	}
	defer lines.Close()
	for lines.Next() {
		var m ChatMessage
		if err := lines.Scan(&m.ID, &m.Time, &m.Kind, &m.Author, &m.Company, &m.Text, &m.visit); err != nil {
			return nil, err
		}
		if v := byID[m.visit]; v != nil {
			v.Lines = append(v.Lines, m)
		}
	}
	return out, lines.Err()
}

type pastAddress struct {
	IP     string           `json:"ip"`
	Host   string           `json:"host"`
	Local  bool             `json:"local"`
	Visits int              `json:"visits"`
	First  time.Time        `json:"first"`
	Last   time.Time        `json:"last"`
	Others []map[string]any `json:"others"` // players who came from the same address
}

func (s *store) pastAddresses(key string) ([]*pastAddress, error) {
	rows, err := s.db.Query(`SELECT ip,COUNT(*),MIN(started),MAX(IFNULL(ended,seen)) FROM visits WHERE pubkey=? AND web=0 GROUP BY ip ORDER BY 4 DESC LIMIT 100`, ownKey(key))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out, byIP := []*pastAddress{}, map[string]*pastAddress{}
	for rows.Next() {
		a := &pastAddress{Others: []map[string]any{}}
		if err := rows.Scan(&a.IP, &a.Visits, &a.First, &a.Last); err != nil {
			return nil, err
		}
		if ip, err := netip.ParseAddr(a.IP); err == nil {
			a.Local = ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
		}
		out, byIP[a.IP] = append(out, a), a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	more, err := s.db.Query(`SELECT o.ip,o.pubkey,o.name,MAX(o.id) FROM visits o WHERE o.web=0 AND o.pubkey<>? AND o.ip IN (SELECT ip FROM visits WHERE pubkey=? AND web=0) GROUP BY o.ip,o.pubkey,o.name ORDER BY 4 DESC LIMIT 500`, ownKey(key), ownKey(key))
	if err != nil {
		return nil, err
	}
	defer more.Close()
	for more.Next() {
		var ip, other, name string
		var id int64
		if err := more.Scan(&ip, &other, &name, &id); err != nil {
			return nil, err
		}
		if a := byIP[ip]; a != nil {
			if other == "" {
				other = noKey
			}
			if !slices.ContainsFunc(a.Others, func(o map[string]any) bool { return o["key"] == other }) {
				a.Others = append(a.Others, map[string]any{"key": other, "name": name})
			}
		}
	}
	return out, more.Err()
}

// hosts looks up the names of a few addresses.
func hosts(ctx context.Context, list []*pastAddress) {
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	var wait sync.WaitGroup
	for _, a := range list[:min(5, len(list))] {
		wait.Go(func() {
			if names, err := net.DefaultResolver.LookupAddr(ctx, a.IP); err == nil && len(names) > 0 {
				a.Host = strings.TrimSuffix(names[0], ".")
			}
		})
	}
	wait.Wait()
}

func validKey(key string) bool { return key == noKey || len(key) == 64 && hexKey.MatchString(key) }

func (s *server) getHistoryPlayers(w http.ResponseWriter, r *http.Request, _ *Admin) {
	list, err := s.db.pastPlayers()
	if err != nil {
		oops(w, err)
		return
	}
	warned := s.rules.warningsNow()
	for _, p := range list {
		if p.Warnings = warned[p.Key]; p.Warnings == nil {
			p.Warnings = []shownWarning{}
		}
	}
	var lines, visits int64
	s.db.db.QueryRow(`SELECT (SELECT COUNT(*) FROM chat),(SELECT COUNT(*) FROM visits)`).Scan(&lines, &visits)
	reply(w, map[string]any{"players": list, "days": s.db.historyDays(), "lines": lines, "visits": visits, "bans": s.rules.bansNow()})
}

func (s *server) getHistoryPlayer(w http.ResponseWriter, r *http.Request, _ *Admin) {
	q := r.URL.Query()
	key := q.Get("key")
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	if !validKey(key) {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	visits, err := s.db.pastVisits(key, before, visitsAtOnce)
	if err != nil {
		oops(w, err)
		return
	}
	out := map[string]any{"key": key, "visits": visits, "more": len(visits) == visitsAtOnce}
	if before == 0 {
		list, err := s.db.pastAddresses(key)
		if err != nil {
			oops(w, err)
			return
		}
		hosts(r.Context(), list)
		out["addresses"] = list
		access := []map[string]any{}
		if s.game.snapshot().Game.Connected && key != noKey {
			if all, err := s.companyKeys(r.Context()); err == nil {
				for id, keys := range all {
					if slices.Contains(keys, key) {
						temporary, _ := s.temporaryKeys(id)
						access = append(access, map[string]any{"id": id, "temporary": temporary[key]})
					}
				}
			}
		}
		slices.SortFunc(access, func(a, b map[string]any) int { return a["id"].(int) - b["id"].(int) })
		out["access"] = access
	}
	reply(w, out)
}

// getHistorySearch finds words in the chat of all players, also in lines from before the history of players.
func (s *server) getHistorySearch(w http.ResponseWriter, r *http.Request, _ *Admin) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) < 2 {
		fail(w, http.StatusBadRequest, "history_short")
		return
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
	rows, err := s.db.db.Query(`SELECT c.id,c.time,c.kind,c.author,c.company,c.text,IFNULL(v.pubkey,'?') FROM chat c LEFT JOIN visits v ON v.id=c.visit
		WHERE c.text LIKE ? AND c.kind IN ('chat','team','private','admin','admin_private','admin_company') ORDER BY c.id DESC LIMIT 300`, like)
	if err != nil {
		oops(w, err)
		return
	}
	defer rows.Close()
	type found struct {
		ChatMessage
		Key string `json:"key"`
	}
	out := []found{}
	for rows.Next() {
		var f found
		if err := rows.Scan(&f.ID, &f.Time, &f.Kind, &f.Author, &f.Company, &f.Text, &f.Key); err != nil {
			oops(w, err)
			return
		}
		switch f.Key {
		case "":
			f.Key = noKey
		case "?":
			f.Key = ""
		}
		out = append(out, f)
	}
	reply(w, out)
}

// getHistoryFile gives everything about one player as a text.
func (s *server) getHistoryFile(w http.ResponseWriter, r *http.Request, a *Admin) {
	key := r.URL.Query().Get("key")
	if !validKey(key) {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	visits, err := s.db.pastVisits(key, 0, 0)
	if err != nil {
		oops(w, err)
		return
	}
	names := map[int]string{}
	for _, c := range s.game.snapshot().Companies {
		names[c.ID] = c.Name
	}
	s.log(a, "history_export", "%s", s.db.playerName(key))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="player-`+strings.ToLower(key[:min(12, len(key))])+"-"+time.Now().Format("20060102")+`.txt"`)
	fmt.Fprint(w, historyText(s.db.playerName(key), key, visits, names))
}

func (s *store) playerName(key string) string {
	var name string
	if s.db.QueryRow(`SELECT name FROM visits WHERE pubkey=? ORDER BY id DESC LIMIT 1`, ownKey(key)).Scan(&name) != nil {
		s.db.QueryRow(`SELECT name FROM players WHERE pubkey=?`, key).Scan(&name)
	}
	return name
}

func historyText(name, key string, visits []*pastVisit, companies map[int]string) string {
	const form = "2006-01-02 15:04:05"
	b := &strings.Builder{}
	fmt.Fprintf(b, "Player:     %s\nPublic key: %s\nVisits:     %d\nTimes:      %s\n", name, key, len(visits), time.Now().Format("MST -07:00"))
	company := func(id int) string {
		if n := companies[id]; n != "" {
			return fmt.Sprintf("%s (#%d)", n, id)
		}
		return fmt.Sprintf("#%d", id)
	}
	for i := len(visits) - 1; i >= 0; i-- {
		v := visits[i]
		end := "still here"
		if v.End != nil {
			end = v.End.Local().Format(form)
		}
		fmt.Fprintf(b, "\n=== %s - %s  %s  %s", v.Start.Local().Format(form), end, v.IP, v.Name)
		if v.Reason != "" {
			fmt.Fprintf(b, "  (%s)", v.Reason)
		}
		b.WriteString("\n")
		for _, m := range v.Lines {
			fmt.Fprintf(b, "%s  ", m.Time.Local().Format(form))
			switch m.Kind {
			case "chat":
				fmt.Fprintf(b, "%s: %s\n", m.Author, m.Text)
			case "team", "private", "admin_private":
				fmt.Fprintf(b, "[%s] %s: %s\n", m.Kind, m.Author, m.Text)
			case "company":
				fmt.Fprintf(b, "* joined company %s\n", company(m.Company))
			case "rename":
				fmt.Fprintf(b, "* changed the name from %s to %s\n", m.Author, m.Text)
			default:
				fmt.Fprintf(b, "* %s %s\n", m.Kind, m.Text)
			}
		}
	}
	return b.String()
}

func (s *server) postHistory(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action, Key, Note string
		ID                int64
		Days              int
	}
	if !readJSON(w, r, &in) {
		return
	}
	db, h := s.db.db, &s.history
	var err error
	run := func(query string, args ...any) {
		if err == nil {
			_, err = db.Exec(query, args...)
		}
	}
	if slices.Contains([]string{"player", "note", "pardon", "unban"}, in.Action) && (!validKey(in.Key) || in.Action != "player" && in.Key == noKey) {
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	switch in.Action {
	case "note":
		if in.Note = strings.TrimSpace(in.Note); utf8.RuneCountInString(in.Note) > 1000 {
			fail(w, http.StatusBadRequest, "bad_text")
			return
		}
		// Who is here while their history gets deleted has a visit, but no row of their own.
		run(`INSERT INTO players (pubkey,name,seen,note) VALUES (?,?,UTC_TIMESTAMP(),?) ON DUPLICATE KEY UPDATE note=VALUES(note)`, in.Key, s.db.playerName(in.Key), in.Note)
		s.log(a, "history_note", "%s", s.db.playerName(in.Key))
	case "unban":
		s.rules.lift(r.Context(), func(b *autoBan) bool { return b.Key == in.Key })
		s.log(a, "history_unban", "%s", s.db.playerName(in.Key))
	case "pardon":
		s.rules.pardon(ownKey(in.Key))
		s.log(a, "history_pardon", "%s", s.db.playerName(in.Key))
	case "line":
		run(`DELETE FROM chat WHERE id=?`, in.ID)
		s.log(a, "history_line", "")
	case "visit":
		run(`DELETE FROM chat WHERE visit=? AND visit<>0`, in.ID)
		run(`DELETE FROM visits WHERE id=?`, in.ID)
		h.again(func(v *visit) bool { return v.id == in.ID })
		s.log(a, "history_visit", "")
	case "player":
		run(`DELETE c FROM chat c JOIN visits v ON v.id=c.visit WHERE v.pubkey=?`, ownKey(in.Key))
		run(`DELETE FROM visits WHERE pubkey=?`, ownKey(in.Key))
		run(`DELETE FROM players WHERE pubkey=? AND role=''`, in.Key) // a role lasts until it is taken away
		run(`UPDATE players SET note='' WHERE pubkey=?`, in.Key)
		if in.Key != noKey {
			s.rules.pardon(in.Key)
		}
		h.again(func(v *visit) bool { return v.key == ownKey(in.Key) })
		s.log(a, "history_player", "%s", in.Key[:min(8, len(in.Key))])
	case "chat":
		run(`DELETE FROM chat`)
		s.log(a, "history_chat", "")
	case "all":
		run(`DELETE FROM chat`)
		run(`DELETE FROM visits`)
		run(`DELETE FROM players WHERE role=''`)
		run(`UPDATE players SET note=''`)
		s.rules.pardon("")
		h.again(func(*visit) bool { return true })
		s.log(a, "history_all", "")
	case "days":
		if !slices.Contains([]int{0, 7, 30, 90, 180, 365, 730}, in.Days) {
			fail(w, http.StatusBadRequest, "bad_value")
			return
		}
		if err = s.db.setOption(historyOption, strconv.Itoa(in.Days)); err == nil {
			err = s.db.forgetOld()
		}
		s.log(a, "history_days", "%d", in.Days)
	default:
		fail(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err != nil {
		oops(w, err)
		return
	}
	s.hub.broadcast("history", nil)
	reply(w, map[string]bool{"ok": true})
}
