package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// Messages to players: templates with colours and pictures made of characters, and messages the
// server sends on its own when something happens.

const (
	maxMessageText = 600
	maxPieces      = 81   // 27 groups of three, STR_M.. in gamescript/lang/english.txt
	maxMessageJSON = 8500 // the game takes 9000 bytes
	maxTemplates   = 60
	maxRules       = 100
)

// The order of fonts, colours and icons is the one of tools/make_script_texts.py.
var (
	msgFonts   = []string{"n", "b", "m", "t"} // normal, big, monospaced, tiny
	msgColours = []string{"black", "gray", "silver", "red", "brown", "ltbrown", "orange", "gold", "yellow", "green", "dkgreen",
		"blue", "ltblue", "dkblue", "purple", "cream"}
	msgIcons = []rune{0, 0xE2B4, 0xE2B6, 0xE2B5, 0xE2B7, 0xE2B8, 0xE2AC, 0xE2AD, 0xE29B, 0xE29C}
)

// msgPiece is a part of a line in one style.
type msgPiece struct {
	Text   string `json:"t"`
	Colour string `json:"c,omitempty"`
	Font   string `json:"f,omitempty"`
}

type msgTemplate struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Builtin string       `json:"builtin,omitempty"` // the original it was made from
	Lines   [][]msgPiece `json:"lines"`
}

// msgRule is one automatic message.
type msgRule struct {
	ID       string   `json:"id"`
	Event    string   `json:"event"`
	Name     string   `json:"name,omitempty"`
	Enabled  bool     `json:"enabled"`
	Via      string   `json:"via"` // news, window or chat
	To       string   `json:"to"`  // all, player or company
	Template string   `json:"template"`
	Align    string   `json:"align"` // of the text: left, right or nothing for the middle
	Texts    []string `json:"texts"` // they take turns

	Number     int64  `json:"number"`     // what the event compares with
	Delay      int    `json:"delay"`      // seconds
	Cooldown   int    `json:"cooldown"`   // minutes
	MinPlayers int    `json:"minPlayers"` // connected players
	Minutes    int    `json:"minutes"`    // for interval
	Time       string `json:"time"`       // for daily and calendar
	Days       []int  `json:"days"`       // for daily, 0 is Sunday, empty means every day
	Date       string `json:"date"`       // for calendar, MM-DD
	Words      string `json:"words"`      // for chat_word, separated by commas
}

// msgEvent describes what can start a message, for checks and for the web interface.
type msgEvent struct {
	Key    string   `json:"key"`
	Group  string   `json:"group"`
	To     []string `json:"to"`
	Vars   []string `json:"vars,omitempty"`
	Number []int64  `json:"number,omitempty"` // default, minimum, maximum
	Delay  int      `json:"delay"`
}

var (
	toAll     = []string{"all"}
	toPlayer  = []string{"player", "all"}
	toCompany = []string{"company", "all"}
	msgEvents = []msgEvent{
		{Key: "player_joined", Group: "players", To: toPlayer, Vars: []string{"player"}, Delay: 5},
		{Key: "player_first", Group: "players", To: toPlayer, Vars: []string{"player"}, Delay: 5},
		{Key: "player_left", Group: "players", To: toAll, Vars: []string{"player"}},
		{Key: "players_online", Group: "players", To: toAll, Vars: []string{"value"}, Number: []int64{5, 1, 255}},
		{Key: "chat_word", Group: "players", To: toPlayer, Vars: []string{"player"}},
		{Key: "company_new", Group: "companies", To: []string{"all", "company"}, Vars: []string{"company", "player"}, Delay: 3},
		{Key: "company_value", Group: "companies", To: []string{"all", "company"}, Vars: []string{"company", "value"}, Number: []int64{1000000, 1, 1e15}},
		{Key: "company_vehicles", Group: "companies", To: []string{"all", "company"}, Vars: []string{"company", "value"}, Number: []int64{100, 1, 1000000}},
		{Key: "company_leader", Group: "companies", To: toAll, Vars: []string{"company", "previous", "value"}},
		{Key: "company_debt", Group: "companies", To: toCompany, Vars: []string{"company"}, Number: []int64{1, 1, 3}},
		{Key: "company_bankrupt", Group: "companies", To: toAll, Vars: []string{"company"}},
		{Key: "company_closed", Group: "companies", To: toAll, Vars: []string{"company"}},
		{Key: "company_opened", Group: "companies", To: toAll, Vars: []string{"company", "value"}},
		{Key: "company_claimed", Group: "companies", To: []string{"all", "company"}, Vars: []string{"company", "player"}},
		{Key: "company_expired", Group: "companies", To: toAll, Vars: []string{"company", "value"}},
		{Key: "new_year", Group: "world", To: toAll, Vars: []string{"first", "second", "third"}, Number: []int64{1, 1, 1000}, Delay: 3},
		{Key: "year_reached", Group: "world", To: toAll, Number: []int64{2000, 1, 5000000}},
		{Key: "town_population", Group: "world", To: toAll, Vars: []string{"town", "value"}, Number: []int64{10000, 100, 10000000}},
		{Key: "contest_start", Group: "events", To: toAll, Vars: []string{"contest", "value"}},
		{Key: "contest_end", Group: "events", To: toAll, Vars: []string{"contest", "company", "first", "second", "third"}},
		{Key: "map_change", Group: "events", To: toAll, Vars: []string{"value"}},
		{Key: "interval", Group: "times", To: toAll},
		{Key: "daily", Group: "times", To: toAll},
		{Key: "calendar", Group: "times", To: toAll},
		{Key: "server_stop", Group: "server", To: toAll, Delay: 15},
		{Key: "server_slow", Group: "server", To: toAll, Vars: []string{"value"}, Number: []int64{70, 5, 99}},
		{Key: "paused", Group: "server", To: toAll},
		{Key: "unpaused", Group: "server", To: toAll},
	}
	generalVars = []string{"server", "date", "year", "time", "players", "companies", "rules"}
)

func msgEventOf(key string) *msgEvent {
	for i := range msgEvents {
		if msgEvents[i].Key == key {
			return &msgEvents[i]
		}
	}
	return nil
}

/* ---- text to pieces ---- */

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// fill puts values in once, so that a name like {server} stays a name.
func fill(s string, vars map[string]string) string {
	return placeholder.ReplaceAllStringFunc(s, func(p string) string {
		if v, ok := vars[p[1:len(p)-1]]; ok {
			return v
		}
		return p
	})
}

func isSpace(r rune) bool { return r == ' ' || r == 0xA0 }

// codeError is an error the web interface translates.
type codeError string

func (e codeError) Error() string { return string(e) }

// cleanMessage keeps line breaks and the icons of the game.
func cleanMessage(s string) string {
	return strings.Map(func(c rune) rune {
		if c == '\n' || slices.Index(msgIcons, c) > 0 {
			return c
		}
		if c < 32 || c == 127 || c >= 0xE000 && c <= 0xF8FF || c == 0x200E || c == 0x200F || c >= 0x2028 && c <= 0x202E || c == 0xFFFD {
			return -1
		}
		return c
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}

func (t *msgTemplate) check() error {
	t.Name = cleanText(t.Name)
	if utf8.RuneCountInString(t.Name) > 60 || t.Name == "" && t.Builtin == "" {
		return codeError("msg_name")
	}
	if len(t.Lines) == 0 || len(t.Lines) > 40 {
		return codeError("msg_lines")
	}
	runes, text := 0, false
	for _, l := range t.Lines {
		for i := range l {
			l[i].Text = strings.ReplaceAll(cleanMessage(l[i].Text), "\n", " ")
			if l[i].Colour != "" && !slices.Contains(msgColours, l[i].Colour) || l[i].Font != "" && !slices.Contains(msgFonts, l[i].Font) {
				return codeError("bad_value")
			}
			runes += utf8.RuneCountInString(l[i].Text)
			text = text || strings.Contains(l[i].Text, "{text}")
		}
	}
	if runes > 3000 {
		return codeError("msg_long")
	}
	if !text {
		return codeError("msg_no_text")
	}
	_, err := messagePieces(t.Lines, map[string]string{"text": "x"})
	return err
}

func cleanTexts(list []string) ([]string, error) {
	out := []string{}
	for _, t := range list {
		if t = strings.TrimSpace(cleanMessage(t)); t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > maxMessageText {
			return nil, codeError("msg_long")
		}
		out = append(out, t)
	}
	if len(out) > 50 {
		return nil, codeError("msg_long")
	}
	return out, nil
}

func (r *msgRule) check() (err error) {
	e := msgEventOf(r.Event)
	if e == nil {
		return codeError("bad_value")
	}
	r.Name = cleanText(r.Name)
	if r.Texts, err = cleanTexts(r.Texts); err != nil {
		return err
	}
	if r.Enabled && len(r.Texts) == 0 {
		return codeError("msg_empty")
	}
	if utf8.RuneCountInString(r.Name) > 60 || !slices.Contains([]string{"news", "window", "chat"}, r.Via) || !slices.Contains(e.To, r.To) || !slices.Contains(msgAligns, r.Align) || r.Via == "news" && r.To == "player" {
		return codeError("bad_value")
	}
	if e.Number == nil {
		r.Number = 0
	} else if r.Number < e.Number[1] || r.Number > e.Number[2] {
		return codeError("msg_number")
	}
	if r.Delay < 0 || r.Delay > 600 || r.Event == "server_stop" && r.Delay > 45 || r.Cooldown < 0 || r.Cooldown > 100000 || r.MinPlayers < 0 || r.MinPlayers > 255 {
		return codeError("msg_number")
	}
	switch r.Event {
	case "interval":
		if r.Minutes < 1 || r.Minutes > 100000 {
			return codeError("msg_number")
		}
	case "daily", "calendar":
		if !clockForm.MatchString(r.Time) {
			return codeError("msg_time")
		}
		if _, err := time.Parse("2006-01-02", "2024-"+r.Date); r.Event == "calendar" && err != nil {
			return codeError("msg_time")
		}
		for _, d := range r.Days {
			if d < 0 || d > 6 {
				return codeError("msg_time")
			}
		}
	case "chat_word":
		if r.Words = cleanText(r.Words); r.Words == "" && r.Enabled || len(r.Words) > 300 {
			return codeError("msg_words")
		}
	}
	return nil
}

/* ---- database ---- */

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// msgItems reads templates or rules; table is one of our own names.
func msgItems[T any](s *store, table string) ([]*T, error) {
	rows, err := s.db.Query(`SELECT data FROM ` + table + ` ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*T{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		v := new(T)
		if err := json.Unmarshal([]byte(data), v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *store) saveMsgItem(table, id string, v any) error {
	b, err := json.Marshal(v)
	if err == nil {
		_, err = s.db.Exec(`INSERT INTO `+table+` (id, created, data) VALUES (?,?,?) ON DUPLICATE KEY UPDATE data=VALUES(data)`, id, time.Now().UTC(), string(b))
	}
	return err
}

type msgEntry struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Admin    string    `json:"admin,omitempty"`
	Event    string    `json:"event,omitempty"`
	Name     string    `json:"name,omitempty"`
	Via      string    `json:"via"`
	To       string    `json:"to"`
	Text     string    `json:"text"`
	Fallback string    `json:"fallback,omitempty"` // why it went to the chat instead
	Error    string    `json:"error,omitempty"`
}

func (s *store) addMsgLog(e *msgEntry) {
	b, err := json.Marshal(e)
	if err == nil {
		_, err = s.db.Exec(`INSERT INTO message_log (time, data) VALUES (?,?)`, e.Time, string(b))
	}
	if err == nil {
		_, err = s.db.Exec(`DELETE FROM message_log WHERE id <= (SELECT * FROM (SELECT id FROM message_log ORDER BY id DESC LIMIT 1 OFFSET 300) old)`)
	}
	if err != nil {
		log.Printf("messages: %v", err)
	}
}

func (s *store) msgLog(limit int) ([]msgEntry, error) {
	rows, err := s.db.Query(`SELECT id, data FROM message_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []msgEntry{}
	for rows.Next() {
		var id int64
		var data sql.RawBytes
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		var e msgEntry
		if json.Unmarshal(data, &e) == nil {
			e.ID = id
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

/* ---- sending ---- */

type messages struct {
	srv *server

	mu        sync.RWMutex
	templates []*msgTemplate
	rules     []*msgRule
	turn      map[string]int       // which of its texts a rule sends next
	sent      map[string]time.Time // when a rule was last used
	firsts    map[uint32]bool      // connected players: whether they are here for the first time

	sending   sync.Mutex
	pauseSaid atomic.Bool // the messages about the coming pause are out already
}

func (m *messages) load() error {
	done, err := m.srv.db.option("messages_seeded")
	if err != nil {
		return err
	}
	if done == "" {
		if err := m.seed(true); err != nil {
			return err
		}
	} else if done == "1" { // events added in 1.13.0
		if err := m.seedNew("company_opened", "company_claimed", "company_expired"); err != nil {
			return err
		}
	}
	if done == "1" || done == "2" { // and in 1.19.0
		if err := m.seedNew("contest_start", "contest_end", "map_change"); err != nil {
			return err
		}
	}
	if done != "3" {
		if err := m.srv.db.setOption("messages_seeded", "3"); err != nil {
			return err
		}
	}
	return m.reload()
}

func (m *messages) reload() error {
	t, err := msgItems[msgTemplate](m.srv.db, "message_templates")
	if err != nil {
		return err
	}
	r, err := msgItems[msgRule](m.srv.db, "message_rules")
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.templates, m.rules = t, r
	return nil
}

func (m *messages) template(id string) [][]msgPiece {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, t := range m.templates {
		if t.ID == id {
			return t.Lines
		}
	}
	return [][]msgPiece{{{Text: "{text}", Font: "b"}}}
}

func pounds(n int64) string {
	sign, t := "", strconv.FormatInt(n, 10)
	if n < 0 {
		sign, t = "-", t[1:]
	}
	return sign + "£" + thousands(t)
}

func thousands(t string) string {
	for i := len(t) - 3; i > 0; i -= 3 {
		t = t[:i] + "," + t[i:]
	}
	return t
}

func people(s Snapshot) (out []Client) {
	for _, c := range s.Clients {
		if !c.Web {
			out = append(out, c)
		}
	}
	return out
}

// vars are the values every message can use.
func (m *messages) vars(s Snapshot, more map[string]string) map[string]string {
	date := s.Game.Date
	if t, err := time.Parse("2006-01-02", date); err == nil {
		date = t.Format("2 Jan 2006")
	}
	year, _, _ := strings.Cut(s.Game.Date, "-")
	v := map[string]string{"server": s.Game.Server, "date": date, "year": strings.TrimLeft(year, "0"), "time": time.Now().Format("15:04"),
		"players": strconv.Itoa(len(people(s))), "companies": strconv.Itoa(len(s.Companies)), "rules": m.srv.rules.text()}
	for k, x := range more {
		v[k] = x
	}
	return v
}

type outgoing struct {
	via, template, align string
	text                 string // text with the values already in
	vars                 map[string]string
	company              int      // 0 for everyone
	clients              []uint32 // or only to these players
}

// deliver sends a message and says why it had to go to the chat instead, if it did.
// compact leaves only the text in small letters when it would not fit on the screen with its look.
func compact(lines [][]msgPiece, text string) [][]msgPiece {
	n := len(lines)
	for _, l := range strings.Split(text, "\n") {
		n += 1 + utf8.RuneCountInString(l)/46
	}
	if n <= 24 {
		return lines
	}
	return [][]msgPiece{single("{text}", "", "")}
}

// deliver sends a message and keeps it in the history.
func (m *messages) deliver(ctx context.Context, o outgoing) (string, error) {
	fallback, err := m.push(ctx, o)
	if err == nil {
		m.srv.history.told("notice", o.clients, o.company, strings.TrimSpace(strings.Map(func(r rune) rune {
			if slices.Index(msgIcons, r) > 0 {
				return -1
			}
			return r
		}, o.text)))
	}
	return fallback, err
}

func (m *messages) push(ctx context.Context, o outgoing) (fallback string, err error) {
	m.sending.Lock()
	defer m.sending.Unlock()
	g, s := m.srv.game, m.srv.game.snapshot()
	if !s.Game.Connected {
		return "", codeError("offline")
	}
	if o.via != "chat" {
		switch {
		case !s.Game.Script:
			fallback = "msg_no_script"
		case !s.Game.Styled:
			fallback = "msg_old_script"
		case s.Game.Paused:
			fallback = "msg_paused"
		}
	}
	var windows [][]styledRow
	if o.via != "chat" && fallback == "" {
		vars := map[string]string{"text": o.text}
		for k, v := range o.vars {
			vars[k] = v
		}
		if windows, err = pcFonts.layout(m.template(o.template), vars, o.via, o.align); err == codeError("msg_long") || err == codeError("msg_pieces") {
			fallback, err = "msg_long", nil // long rules of the server, for example
		} else if err != nil {
			return "", err
		}
	}
	if o.via == "chat" || fallback != "" {
		for _, l := range strings.Split(o.text, "\n") {
			if l = strings.TrimSpace(strings.Map(func(r rune) rune {
				if slices.Index(msgIcons, r) > 0 {
					return -1
				}
				return r
			}, l)); l == "" {
				continue
			}
			for _, part := range chatParts(l) {
				switch {
				case o.clients != nil:
					for _, id := range o.clients {
						err = errors.Join(err, g.announce(5, 2, id, part))
					}
				case o.company > 0:
					err = errors.Join(err, g.announce(4, 1, uint32(o.company-1), part))
				default:
					err = errors.Join(err, g.announce(3, 0, 0, part))
				}
			}
		}
		return fallback, err
	}
	req, web := map[string]any{}, []uint32{}
	if o.via == "window" {
		to := o.clients
		if to == nil {
			for _, c := range s.Clients {
				if o.company == 0 || c.Company == o.company {
					to = append(to, c.ID)
				}
			}
		}
		if len(to) == 0 {
			return "", codeError("msg_nobody")
		}
		// The live game on the web has other letters.
		to = slices.DeleteFunc(slices.Clone(to), func(id uint32) bool {
			i := slices.IndexFunc(s.Clients, func(c Client) bool { return c.ID == id && c.Web })
			if i >= 0 {
				web = append(web, id)
			}
			return i >= 0
		})
		req["clients"] = to
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// The first window comes last, so that it lies on the top.
	show := func(windows [][]styledRow) error {
		for _, rows := range slices.Backward(windows) {
			pieces, err := rowPieces(rows)
			if err != nil {
				return err
			}
			req["pieces"] = pieces
			if _, err := m.srv.script(ctx, o.company, "message", req); err != nil {
				return err
			}
		}
		return nil
	}
	if len(web) > 0 {
		vars := map[string]string{"text": o.text}
		for k, v := range o.vars {
			vars[k] = v
		}
		other, err := webFonts.layout(m.template(o.template), vars, o.via, o.align)
		if err != nil {
			other = windows
		}
		all := req["clients"]
		req["clients"] = web
		if err := show(other); err != nil {
			return "", err
		}
		if len(all.([]uint32)) == 0 {
			return "", nil
		}
		req["clients"] = all
	}
	return "", show(windows)
}

// chatParts cuts long lines, the game shows at most 900 bytes and players see less.
func chatParts(l string) (out []string) {
	for utf8.RuneCountInString(l) > 200 {
		r := []rune(l)
		cut := 200
		for i := 199; i > 120; i-- {
			if r[i] == ' ' {
				cut = i
				break
			}
		}
		out, l = append(out, strings.TrimSpace(string(r[:cut]))), strings.TrimSpace(string(r[cut:]))
	}
	return append(out, l)
}

func (m *messages) record(e *msgEntry) {
	e.Time = time.Now().UTC()
	m.srv.db.addMsgLog(e)
	m.srv.hub.broadcast("messages", nil)
}

// happened is one event with everything a message about it needs.
type happened struct {
	event   string
	vars    map[string]string
	client  uint32
	company int
	match   func(*msgRule) bool
}

// fire sends all switched on messages of an event.
func (m *messages) fire(ctx context.Context, h happened) {
	snap := m.srv.game.snapshot()
	m.mu.Lock()
	todo := m.due(snap, h)
	m.mu.Unlock()
	for _, r := range todo {
		go func() {
			delay := time.Duration(r.Delay) * time.Second
			if r.Event == "server_stop" {
				delay = 0 // there it is the time players get to read it
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			m.send(ctx, r, h, "")
		}()
	}
}

// due returns the messages to be sent for an event and counts them as sent. The caller holds the lock.
func (m *messages) due(snap Snapshot, h happened) (todo []*msgRule) {
	for _, r := range m.rules {
		if !r.Enabled || r.Event != h.event || h.match != nil && !h.match(r) {
			continue
		}
		if len(people(snap)) < r.MinPlayers || r.Cooldown > 0 && time.Since(m.sent[r.ID]) < time.Duration(r.Cooldown)*time.Minute {
			continue
		}
		m.sent[r.ID] = time.Now()
		todo = append(todo, r)
	}
	return todo
}

// send sends a rule. admin is set for a trial.
func (m *messages) send(ctx context.Context, r *msgRule, h happened, admin string) (string, error) {
	snap := m.srv.game.snapshot()
	if h.client != 0 && r.To == "player" && !slices.ContainsFunc(snap.Clients, func(c Client) bool { return c.ID == h.client }) {
		return "", codeError("msg_nobody") // has left in the meantime
	}
	if len(r.Texts) == 0 {
		return "", codeError("msg_empty")
	}
	m.mu.Lock()
	text := r.Texts[m.turn[r.ID]%len(r.Texts)]
	m.turn[r.ID]++
	m.mu.Unlock()
	vars := m.vars(snap, h.vars)
	o := outgoing{via: r.Via, template: r.Template, align: r.Align, text: fill(text, vars), vars: vars}
	e := &msgEntry{Admin: admin, Event: r.Event, Name: r.Name, Via: r.Via, To: "all", Text: o.text}
	switch r.To {
	case "player":
		o.clients, e.To = []uint32{h.client}, vars["player"]
	case "company":
		o.company, e.To = h.company, vars["company"]
	}
	var err error
	if e.Fallback, err = m.deliver(ctx, o); err != nil {
		e.Error = err.Error()
	}
	m.record(e)
	return e.Fallback, err
}

// beforePause sends the messages about a pause from the web before the game stops, because a paused
// game shows neither newspapers nor windows.
func (m *messages) beforePause(ctx context.Context) {
	snap := m.srv.game.snapshot()
	if !snap.Game.Connected || snap.Game.Paused {
		return
	}
	m.mu.Lock()
	todo := m.due(snap, happened{event: "paused"})
	m.mu.Unlock()
	m.pauseSaid.Store(true)
	shown := false
	for _, r := range todo {
		if r.Delay > 0 { // that one comes during the pause
			go func() {
				time.Sleep(time.Duration(r.Delay) * time.Second)
				m.send(context.WithoutCancel(ctx), r, happened{event: "paused"}, "")
			}()
			continue
		}
		fallback, err := m.send(ctx, r, happened{event: "paused"}, "")
		shown = shown || err == nil && fallback == "" && r.Via != "chat"
	}
	if shown {
		time.Sleep(1500 * time.Millisecond) // until every player has it on the screen
	}
}

// beforeStop tells players that the server ends and gives them time to read it.
func (m *messages) beforeStop(ctx context.Context) {
	snap, wait := m.srv.game.snapshot(), 0
	if !snap.Game.Connected || len(people(snap)) == 0 {
		return
	}
	m.mu.RLock()
	for _, r := range m.rules {
		if r.Enabled && r.Event == "server_stop" && len(people(snap)) >= r.MinPlayers {
			wait = max(wait, r.Delay)
		}
	}
	m.mu.RUnlock()
	m.fire(context.WithoutCancel(ctx), happened{event: "server_stop"})
	select {
	case <-ctx.Done():
	case <-time.After(time.Duration(wait) * time.Second):
	}
}

/* ---- watching the game ---- */

type seenCompany struct {
	Company
	since     time.Time
	announced bool
}

func (c *seenCompany) vehicles() (n int64) {
	for _, v := range c.Vehicles {
		n += int64(v)
	}
	return n
}

// watcher compares the state of the game with the one a moment ago.
type watcher struct {
	web       map[uint32]bool // administrators in a browser who are here
	unsure    map[uint32]int  // players about whom nothing is known yet, and for how many rounds
	m         *messages
	ready     bool
	since     time.Time // of the baseline
	loads     int
	seed      uint32
	here      map[uint32]Client
	firms     map[int]*seenCompany
	most      int
	leader    int
	year      int
	paused    bool // as announced
	slowSince time.Time
	slowSaid  map[string]bool
	towns     map[int]int64
	townsAt   time.Time
	minute    string
	start     map[string]time.Time // of intervals
	once      map[string]bool
}

func crossed(before, now, line int64) bool { return before < line && now >= line }

func (m *messages) watch(ctx context.Context) {
	w := &watcher{m: m, start: map[string]time.Time{}, once: map[string]bool{}, slowSaid: map[string]bool{}, minute: time.Now().Format("2006-01-02 15:04")}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			w.look(ctx, m.srv.game.snapshot(), now)
		}
	}
}

// baseline forgets everything, so that a loaded game does not look like many events.
func (w *watcher) baseline(s Snapshot, now time.Time) {
	w.since = now
	w.ready, w.loads, w.seed, w.most, w.leader, w.year = true, s.Game.Loads, s.Game.Seed, 0, 0, 0
	w.here, w.firms, w.towns = map[uint32]Client{}, map[int]*seenCompany{}, nil
	w.paused = s.Game.Manual
	for _, c := range people(s) {
		w.here[c.ID] = c
	}
	w.most = len(w.here)
	for _, c := range s.Companies {
		w.firms[c.ID] = &seenCompany{c, now, true}
	}
	w.m.srv.game.takeClosed()
}

func gameYear(date string) int {
	y, _, _ := strings.Cut(date, "-")
	n, _ := strconv.Atoi(y)
	return n
}

func (w *watcher) look(ctx context.Context, s Snapshot, now time.Time) {
	if !s.Game.Connected {
		w.ready = false
		return
	}
	if !w.ready || w.loads != s.Game.Loads || w.seed != s.Game.Seed {
		w.baseline(s, now)
		return
	}
	fire := func(h happened) { w.m.fire(ctx, h) }
	// What arrives right after a connection or a load was there before.
	fresh := now.Sub(w.since) < 10*time.Second
	w.players(s, fresh, fire)
	w.companies(s, now, fresh, fire)

	w.years(gameYear(s.Game.Date), fire)

	// The game also pauses by itself while somebody connects.
	if s.Game.Manual != w.paused && s.Game.Manual == s.Game.Paused {
		w.paused = s.Game.Manual
		if said := w.m.pauseSaid.Swap(false); !w.paused || !said {
			fire(happened{event: map[bool]string{true: "paused", false: "unpaused"}[w.paused]})
		}
	}
	w.times(now, fire)
	if v, ok := w.m.srv.status.speed(); ok && !s.Game.Paused {
		w.speed(now, v, fire)
	}
	w.population(ctx, now, s)
}

func (w *watcher) years(y int, fire func(happened)) {
	if y != w.year && y > 0 {
		if before := w.year; before > 0 && y > before {
			top := w.ranking()
			fire(happened{event: "new_year", vars: top, match: func(r *msgRule) bool { return int64(y)%r.Number == 0 }})
			fire(happened{event: "year_reached", match: func(r *msgRule) bool { return crossed(int64(before), int64(y), r.Number) }})
		}
		w.year = y
	}
}

func (w *watcher) players(s Snapshot, fresh bool, fire func(happened)) {
	now := map[uint32]bool{}
	for _, c := range people(s) {
		now[c.ID] = true
		if _, ok := w.here[c.ID]; ok || !c.joined {
			if ok || fresh {
				w.here[c.ID] = c
			}
			continue
		}
		w.m.mu.RLock()
		first, known := w.m.firsts[c.ID]
		w.m.mu.RUnlock()
		if !known && w.unsure[c.ID] < 30 { // the server is slow while somebody loads the map
			if w.unsure == nil {
				w.unsure = map[uint32]int{}
			}
			w.unsure[c.ID]++
			continue
		}
		delete(w.unsure, c.ID)
		w.here[c.ID] = c
		h := happened{event: "player_joined", vars: map[string]string{"player": c.Name}, client: c.ID, company: c.Company}
		if first {
			first := h
			first.event = "player_first"
			fire(first)
		}
		fire(h)
	}
	w.preview(s, fresh, fire)
	for id, c := range w.here {
		if !now[id] {
			delete(w.here, id)
			w.m.mu.Lock()
			delete(w.m.firsts, id)
			w.m.mu.Unlock()
			fire(happened{event: "player_left", vars: map[string]string{"player": c.Name}})
		}
	}
	n := len(w.here)
	if n > w.most {
		before := w.most
		fire(happened{event: "players_online", vars: map[string]string{"value": strconv.Itoa(n)}, match: func(r *msgRule) bool { return crossed(int64(before), int64(n), r.Number) }})
	}
	w.most = n
}

func (w *watcher) companies(s Snapshot, now time.Time, fresh bool, fire func(happened)) {
	closed := w.m.srv.game.takeClosed()
	there := map[int]bool{}
	for _, c := range s.Companies {
		there[c.ID] = true
		old := w.firms[c.ID]
		if old == nil || c.Founded != 0 && old.Founded != 0 && old.Founded != c.Founded {
			w.firms[c.ID] = &seenCompany{c, now, fresh}
			continue
		}
		vars := func(value string) map[string]string { return map[string]string{"company": c.Name, "value": value} }
		if !old.announced && now.Sub(old.since) > 2*time.Second && c.Name != "" {
			old.announced = true
			player := c.Manager
			for _, p := range s.Clients {
				if p.Company == c.ID {
					player = p.Name
					break
				}
			}
			fire(happened{event: "company_new", company: c.ID, vars: map[string]string{"company": c.Name, "player": player}})
		}
		era := fmt.Sprintf("%d/%d/%d", s.Game.Seed, c.ID, c.Founded)
		line := func(event string, before, value int64, text string) {
			fire(happened{event: event, company: c.ID, vars: vars(text), match: func(r *msgRule) bool {
				key := r.ID + era
				if w.once[key] || !crossed(before, value, r.Number) {
					return false
				}
				w.once[key] = true
				return true
			}})
		}
		next := seenCompany{c, old.since, old.announced}
		if old.Value != c.Value && !c.helped {
			line("company_value", old.Value, c.Value, pounds(c.Value))
		}
		if old.vehicles() != next.vehicles() {
			line("company_vehicles", old.vehicles(), next.vehicles(), thousands(strconv.FormatInt(next.vehicles(), 10)))
		}
		if c.Bankrupt > old.Bankrupt {
			fire(happened{event: "company_debt", company: c.ID, vars: vars(""), match: func(r *msgRule) bool { return crossed(int64(old.Bankrupt), int64(c.Bankrupt), r.Number) }})
		}
		*old = next
	}
	for id, c := range w.firms {
		if there[id] {
			continue
		}
		delete(w.firms, id)
		if id == w.leader {
			w.leader = 0
		}
		event := "company_closed"
		if closed[id] == 2 {
			event = "company_bankrupt"
		}
		fire(happened{event: event, vars: map[string]string{"company": c.Name}})
	}
	// The leader changes only by being overtaken.
	var best *seenCompany
	for _, c := range w.firms {
		if c.Value > 1 && !c.helped && (best == nil || c.Value > best.Value) {
			best = c
		}
	}
	if best != nil && best.ID != w.leader {
		if old := w.firms[w.leader]; w.leader != 0 && old != nil {
			if best.Value <= old.Value {
				return
			}
			fire(happened{event: "company_leader", company: best.ID, vars: map[string]string{"company": best.Name, "previous": old.Name, "value": pounds(best.Value)}})
		}
		w.leader = best.ID
	}
}

func (w *watcher) ranking() map[string]string {
	list := []*seenCompany{}
	for _, c := range w.firms {
		list = append(list, c)
	}
	return ranking(list)
}

func ranking(list []*seenCompany) map[string]string {
	slices.SortFunc(list, func(a, b *seenCompany) int { return int(max(-1, min(1, b.Value-a.Value))) })
	out := map[string]string{}
	for i, k := range []string{"first", "second", "third"} {
		if out[k] = "–"; i < len(list) {
			out[k] = fmt.Sprintf("%s (%s)", list[i].Name, pounds(list[i].Value))
		}
	}
	return out
}

func (w *watcher) times(now time.Time, fire func(happened)) {
	w.m.mu.RLock()
	rules := w.m.rules
	w.m.mu.RUnlock()
	minute := now.Format("2006-01-02 15:04")
	changed := minute != w.minute
	w.minute = minute
	for _, r := range rules {
		only := func(x *msgRule) bool { return x == r }
		if r.Event == "interval" {
			key := fmt.Sprintf("%s/%d", r.ID, r.Minutes)
			if from, ok := w.start[key]; !r.Enabled || !ok {
				if r.Enabled {
					w.start[key] = now
				} else {
					delete(w.start, key)
				}
			} else if now.Sub(from) >= time.Duration(r.Minutes)*time.Minute {
				w.start[key] = now
				fire(happened{event: r.Event, match: only})
			}
		} else if changed && r.Enabled && minute[11:] == r.Time &&
			(r.Event == "daily" && (len(r.Days) == 0 || slices.Contains(r.Days, int(now.Weekday()))) || r.Event == "calendar" && minute[5:10] == r.Date) {
			fire(happened{event: r.Event, match: only})
		}
	}
}

func (m *messages) wanted(event string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.ContainsFunc(m.rules, func(r *msgRule) bool { return r.Enabled && r.Event == event })
}

// speed looks at the figures of the page Status. A short hiccup is nothing to talk about.
func (w *watcher) speed(now time.Time, v float64, fire func(happened)) {
	fire(happened{event: "server_slow", vars: map[string]string{"value": strconv.Itoa(int(v)) + " %"}, match: func(r *msgRule) bool {
		since := r.ID + "/slow"
		if v >= float64(r.Number) {
			delete(w.start, since)
			if v >= float64(r.Number)+5 || v >= 99 {
				delete(w.slowSaid, r.ID)
			}
			return false
		}
		if _, ok := w.start[since]; !ok {
			w.start[since] = now
		}
		if w.slowSaid[r.ID] || now.Sub(w.start[since]) < 3*time.Minute {
			return false
		}
		w.slowSaid[r.ID] = true
		return true
	}})
}

func (w *watcher) population(ctx context.Context, now time.Time, s Snapshot) {
	if !s.Game.Script || s.Game.Paused || now.Sub(w.townsAt) < 3*time.Minute || !w.m.wanted("town_population") {
		return
	}
	w.townsAt = now
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := w.m.srv.script(c, 0, "world_towns", nil)
	if err != nil {
		return
	}
	next := map[int]int64{}
	for _, b := range rows {
		var t struct {
			I int
			N string
			P int64
		}
		if json.Unmarshal(b, &t) != nil {
			continue
		}
		next[t.I] = t.P
		if before, ok := w.towns[t.I]; ok {
			w.m.fire(ctx, happened{event: "town_population", vars: map[string]string{"town": t.N, "value": thousands(strconv.FormatInt(t.P, 10))}, match: func(r *msgRule) bool {
				key := fmt.Sprintf("%s/%d/town%d", r.ID, s.Game.Seed, t.I)
				if w.once[key] || !crossed(before, t.P, r.Number) {
					return false
				}
				w.once[key] = true
				return true
			}})
		}
	}
	w.towns = next
}

// chat answers words in the chat.
func (m *messages) chat(c ChatMessage) {
	if c.client <= 1 || c.Kind != "chat" && c.Kind != "team" && c.Kind != "private" {
		return
	}
	text := strings.ToLower(c.Text)
	m.fire(context.Background(), happened{event: "chat_word", vars: map[string]string{"player": c.Author}, client: c.client, company: c.Company, match: func(r *msgRule) bool {
		return hasWord(text, r.Words)
	}})
}

func hasWord(text, words string) bool {
	tokens := strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" .,;:?()\"'", r) })
	for _, w := range strings.Split(strings.ToLower(words), ",") {
		if w = strings.TrimSpace(w); w != "" && (slices.Contains(tokens, w) || strings.Contains(w, " ") && strings.Contains(text, w)) {
			return true
		}
	}
	return false
}
