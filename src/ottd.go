package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Admin protocol packet types (src/network/core/tcp_admin.h).
const (
	admQuit        = 1
	admFrequency   = 2
	admPoll        = 3
	admChat        = 4
	admRcon        = 5
	admScript      = 6
	admPing        = 7
	admExtChat     = 8
	admJoinSecure  = 9
	admAuthReply   = 10
	srvFull        = 100
	srvBanned      = 101
	srvError       = 102
	srvProtocol    = 103
	srvWelcome     = 104
	srvNewGame     = 105
	srvShutdown    = 106
	srvDate        = 107
	srvClientJoin  = 108
	srvClientInfo  = 109
	srvClientUpd   = 110
	srvClientQuit  = 111
	srvClientErr   = 112
	srvCompanyNew  = 113
	srvCompanyInfo = 114
	srvCompanyUpd  = 115
	srvCompanyDel  = 116
	srvCompanyEco  = 117
	srvCompanyStat = 118
	srvChat        = 119
	srvRcon        = 120
	srvConsole     = 121
	srvScript      = 124
	srvRconEnd     = 125
	srvPong        = 126
	srvAuthReq     = 128
	srvEncrypt     = 129
)

const spectator = 255

// Client is a connected player.
type Client struct {
	ID      uint32 `json:"id"`
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Company int    `json:"company"` // 1-based, 255 for spectators
	Web     bool   `json:"web"`
	Key     string `json:"key"` // public key, known shortly after the player joined

	joined bool   // has the map and sees the game
	raw    string // the name in the game, with the tag of a role
}

// Company is the live state of one company.
type Company struct {
	ID        int       `json:"id"` // 1-based
	Name      string    `json:"name"`
	Manager   string    `json:"manager"`
	Colour    int       `json:"colour"`
	Founded   int       `json:"founded"`
	AI        bool      `json:"ai"`
	Bankrupt  int       `json:"bankrupt"`
	Money     int64     `json:"money"`
	Loan      int64     `json:"loan"`
	Income    int64     `json:"income"`
	Value     int64     `json:"value"`
	Rating    int       `json:"rating"`
	Delivered int       `json:"delivered"`
	Vehicles  [5]uint16 `json:"vehicles"` // train, truck, bus, aircraft, ship
	Stations  [5]uint16 `json:"stations"`
	Open      bool      `json:"open"` // open to everyone, see open.go
	Powers    []string  `json:"powers"`

	helped bool // powers have changed its figures, see powers.go
}

// GameInfo describes the running game.
type GameInfo struct {
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
	Server    string `json:"server"`
	Version   string `json:"version"`
	MapX      int    `json:"mapX"`
	MapY      int    `json:"mapY"`
	Seed      uint32 `json:"seed"`
	Climate   int    `json:"climate"`
	Date      string `json:"date"`
	Paused    bool   `json:"paused"`
	Manual    bool   `json:"-"`      // paused by somebody, not only while a player connects
	Script    bool   `json:"script"` // the game script for company changes answers
	Styled    bool   `json:"styled"` // and it can show messages with styles
	Powers    bool   `json:"powers"` // and give powers to companies, the newest thing it can do
	Missing   bool   `json:"missing,omitempty"`
	Loads     int    `json:"loads"` // grows with every loaded or new game
}

type scriptJob struct {
	rows  []json.RawMessage
	err   string
	alive chan struct{}
	done  chan struct{}
}

type rconJob struct {
	lines []string
	done  chan struct{}
}

// Game keeps a permanent connection to the OpenTTD admin port.
type Game struct {
	addr     string
	password func() (string, error)
	hub      *Hub
	onChat   func(ChatMessage)
	bare     func(string) string  // the name of a player without the tag of a role
	onTell   func(uint32, string) // the interface wrote to one player
	onRcon   func(string)         // before a command is sent
	onReady  func()
	onClient func(Client)
	onClosed func(company int, era string)
	isOpen   func(company int, era string) bool
	powers   func(company int, era string) ([]string, bool)
	missing  func() bool // no OpenTTD server is installed yet

	mu        sync.RWMutex
	info      GameInfo
	lastDate  time.Time
	clients   map[uint32]*Client
	companies map[int]*Company
	closed    map[int]int // companies that ended and why, 2 is bankruptcy

	wmu  sync.Mutex
	conn net.Conn
	tx   *ratchet

	rconMu sync.Mutex
	jobMu  sync.Mutex
	job    *rconJob

	scriptMu   sync.Mutex
	scriptJobs map[int]*scriptJob
	scriptID   int
}

func newGame(addr string, password func() (string, error), hub *Hub) *Game {
	return &Game{addr: addr, password: password, hub: hub,
		bare: cleanText, onChat: func(ChatMessage) {}, onClient: func(Client) {}, onClosed: func(int, string) {}, isOpen: func(int, string) bool { return false },
		clients: map[uint32]*Client{}, companies: map[int]*Company{}, closed: map[int]int{}, scriptJobs: map[int]*scriptJob{}}
}

type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if len(r.b) < n {
		r.bad = true
		r.b = nil
		return make([]byte, n)
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}
func (r *reader) u8() int       { return int(r.take(1)[0]) }
func (r *reader) boolean() bool { return r.u8() != 0 }
func (r *reader) u16() uint16   { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *reader) u32() uint32   { return binary.LittleEndian.Uint32(r.take(4)) }
func (r *reader) i64() int64    { return int64(binary.LittleEndian.Uint64(r.take(8))) }
func (r *reader) str() string   { return cleanText(r.rawStr()) }

func (r *reader) rawStr() string {
	for i, c := range r.b {
		if c == 0 {
			s := string(r.b[:i])
			r.b = r.b[i+1:]
			return s
		}
	}
	r.bad = true
	r.b = nil
	return ""
}

// cleanText removes OpenTTD control codes (private use area) and control characters.
func cleanText(s string) string {
	return strings.TrimSpace(strings.Map(func(c rune) rune {
		if c < 32 || c == 127 || (c >= 0xE000 && c <= 0xF8FF) || (c >= 0x200E && c <= 0x200F) || c == 0xFFFD {
			return -1
		}
		return c
	}, s))
}

type writer struct{ b []byte }

func pkt(t byte) *writer               { return &writer{b: []byte{t}} }
func (w *writer) u8(v int) *writer     { w.b = append(w.b, byte(v)); return w }
func (w *writer) u16(v int) *writer    { w.b = binary.LittleEndian.AppendUint16(w.b, uint16(v)); return w }
func (w *writer) u32(v uint32) *writer { w.b = binary.LittleEndian.AppendUint32(w.b, v); return w }
func (w *writer) raw(v []byte) *writer { w.b = append(w.b, v...); return w }
func (w *writer) str(s string) *writer {
	w.b = append(append(w.b, strings.ReplaceAll(s, "\x00", "")...), 0)
	return w
}

var errOffline = errors.New("the game server is not connected")

func (g *Game) send(w *writer) error {
	g.wmu.Lock()
	defer g.wmu.Unlock()
	if g.conn == nil {
		return errOffline
	}
	body := w.b
	if g.tx != nil {
		s, err := g.tx.seal(body, nil)
		if err != nil {
			return err
		}
		body = s
	}
	out := binary.LittleEndian.AppendUint16(make([]byte, 0, len(body)+2), uint16(len(body)+2))
	g.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := g.conn.Write(append(out, body...))
	return err
}

// run keeps the connection alive until ctx ends.
func (g *Game) run(ctx context.Context) {
	last := ""
	for ctx.Err() == nil {
		err := g.session(ctx)
		if ctx.Err() != nil {
			return
		}
		msg := "disconnected"
		if err != nil {
			msg = err.Error()
		}
		if msg != last {
			log.Printf("admin port: %s", msg)
			last = msg
		}
		g.mu.Lock()
		wasUp := g.info.Connected
		g.info.Connected, g.info.Error, g.info.Paused, g.info.Script, g.info.Styled, g.info.Powers = false, msg, false, false, false, false
		g.clients, g.companies = map[uint32]*Client{}, map[int]*Company{}
		g.mu.Unlock()
		g.failJob()
		if wasUp {
			last = ""
		}
		g.publish()
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

func (g *Game) session(ctx context.Context) error {
	pw, err := g.password()
	if err != nil {
		return fmt.Errorf("cannot read the admin password: %w", err)
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(ctx, "tcp", g.addr)
	if err != nil {
		return errors.New("the game server is not reachable")
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	defer c.Close()
	g.wmu.Lock()
	g.conn, g.tx = c, nil
	g.wmu.Unlock()
	defer func() {
		g.wmu.Lock()
		g.conn, g.tx = nil, nil
		g.wmu.Unlock()
	}()

	if err := g.send(pkt(admJoinSecure).str("OpenTTDAdmin").str(version).u16(1 << 1)); err != nil {
		return err
	}
	br := bufio.NewReaderSize(c, 65536)
	var rx *ratchet
	var keys *pake
	head := make([]byte, 2)
	for {
		c.SetReadDeadline(time.Now().Add(90 * time.Second))
		if _, err := io.ReadFull(br, head); err != nil {
			if keys != nil && rx == nil {
				return errors.New("the game server rejected the admin password")
			}
			return errors.New("the connection to the game server was lost")
		}
		n := int(binary.LittleEndian.Uint16(head))
		if n < 3 {
			return errors.New("malformed packet")
		}
		body := make([]byte, n-2)
		if _, err := io.ReadFull(br, body); err != nil {
			return err
		}
		if rx != nil {
			if body, err = rx.open(body); err != nil {
				return errors.New("a packet could not be decrypted")
			}
		}
		if len(body) == 0 {
			return errors.New("empty packet")
		}
		t, r := body[0], &reader{b: body[1:]}
		switch t {
		case srvAuthReq:
			if r.u8() != 1 {
				return errors.New("the game server offers no password authentication")
			}
			key, nonce := r.take(32), r.take(24)
			if keys, err = newPake(key, nonce, pw); err != nil {
				return err
			}
			if err := g.send(pkt(admAuthReply).raw(keys.response)); err != nil {
				return err
			}
		case srvEncrypt:
			if keys == nil {
				return errors.New("unexpected encryption request")
			}
			nonce := r.take(24)
			if rx, err = newRatchet(keys.fromServer, nonce); err != nil {
				return err
			}
			tx, err := newRatchet(keys.toServer, nonce)
			if err != nil {
				return err
			}
			g.wmu.Lock()
			g.tx = tx
			g.wmu.Unlock()
		case srvFull:
			return errors.New("the game server accepts no more admin connections")
		case srvBanned:
			return errors.New("the game server banned this address")
		case srvError:
			if r.u8() == 10 {
				return errors.New("the game server rejected the admin password")
			}
			return errors.New("the game server reported a protocol error")
		case srvShutdown:
			return errors.New("the game server is shutting down")
		default:
			if rx == nil {
				return errors.New("unexpected unencrypted packet")
			}
			g.handle(int(t), r)
		}
	}
}

func (g *Game) subscribe() {
	const poll, daily, weekly, auto = 1, 2, 4, 64
	_ = poll
	for _, f := range [][2]int{{0, daily}, {1, auto}, {2, auto}, {3, weekly}, {4, weekly}, {5, auto}, {6, auto}, {9, auto}} {
		g.send(pkt(admFrequency).u16(f[0]).u16(f[1]))
	}
	for _, t := range []int{0, 1, 2, 3, 4} {
		g.send(pkt(admPoll).u8(t).u32(0xFFFFFFFF))
	}
}

func gameDate(days uint32) string {
	// OpenTTD counts days from year 0 of the proleptic Gregorian calendar.
	t := time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, int(days))
	return t.Format("2006-01-02")
}

// leaveReason names the errors of the game that say something about a player. Not joining a company
// or a full server are errors too.
func leaveReason(code int) string {
	if n, ok := map[int]string{1: "desync", 2: "desync", 3: "lost", 5: "mods", 8: "version", 9: "name", 20: "name", 10: "password", 11: "cheat", 13: "cheat", 12: "kicked", 14: "full", 15: "commands", 16: "timeout", 17: "slow", 18: "timeout", 19: "slow", 21: "allowlist"}[code]; ok {
		return n
	}
	return "error"
}

func (g *Game) handle(t int, r *reader) {
	changed := true
	var event *ChatMessage // what a player did, shown between the chat messages
	g.mu.Lock()
	switch t {
	case srvWelcome:
		g.info = GameInfo{Connected: true, Loads: g.info.Loads + 1, Server: r.str(), Version: r.str()}
		r.boolean()
		r.str()
		g.info.Seed = r.u32()
		g.info.Climate = r.u8()
		g.info.Date = gameDate(r.u32())
		g.info.MapX, g.info.MapY = int(r.u16()), int(r.u16())
		g.lastDate = time.Now()
		g.clients, g.companies = map[uint32]*Client{}, map[int]*Company{}
		log.Printf("connected to %q, OpenTTD %s", g.info.Server, g.info.Version)
		go func() {
			g.subscribe()
			if g.onReady != nil {
				g.onReady()
			}
		}()
	case srvNewGame:
		g.info.Script, g.info.Styled, g.info.Powers = false, false, false
		g.info.Loads++
		g.clients, g.companies = map[uint32]*Client{}, map[int]*Company{}
	case srvDate:
		g.info.Date = gameDate(r.u32())
		g.lastDate = time.Now()
	case srvClientInfo:
		c := &Client{ID: r.u32(), IP: r.str(), raw: r.rawStr()}
		c.Name = g.bare(c.raw)
		r.u8()
		r.u32()
		c.Company = companyNo(r.u8())
		c.Web = c.IP == "127.0.0.1" || c.IP == "::1"
		if c.ID != 1 {
			if old := g.clients[c.ID]; old != nil {
				c.Key, c.joined = old.Key, old.joined
			}
			g.clients[c.ID] = c
			if g.onClient != nil {
				go g.onClient(*c)
			}
		}
	case srvClientJoin:
		id := r.u32()
		go g.send(pkt(admPoll).u8(1).u32(id))
		if c := g.clients[id]; c != nil {
			c.joined = true
			event = &ChatMessage{Kind: "join", Author: c.Name, client: id}
		}
		changed = false
	case srvClientUpd:
		id, raw, co := r.u32(), r.rawStr(), companyNo(r.u8())
		name := g.bare(raw)
		if c := g.clients[id]; c != nil {
			if c.Name != name && g.onClient != nil {
				go g.onClient(Client{ID: id, Name: name})
			}
			switch {
			case c.Name != name:
				event = &ChatMessage{Kind: "rename", Author: c.Name, Text: name, client: id}
			case c.raw != raw && c.raw != "":
				event = &ChatMessage{Kind: "tagged", Author: name, Text: cleanText(raw), client: id}
			case c.Company != co && co == spectator:
				event = &ChatMessage{Kind: "spectate", Author: name, client: id}
			case c.Company != co:
				event = &ChatMessage{Kind: "company", Author: name, Company: co, client: id}
			}
			c.Name, c.raw, c.Company = name, raw, co
		}
	case srvClientQuit, srvClientErr:
		id := r.u32()
		if c := g.clients[id]; c != nil {
			event = &ChatMessage{Kind: "leave", Author: c.Name, client: id}
			if t == srvClientErr {
				event.Text = leaveReason(r.u8())
			}
		}
		delete(g.clients, id)
	case srvCompanyNew:
		id := r.u8()
		go func() {
			g.send(pkt(admPoll).u8(2).u32(uint32(id)))
			g.send(pkt(admPoll).u8(3).u32(0xFFFFFFFF))
		}()
	case srvCompanyInfo:
		c := g.company(r.u8())
		c.Name, c.Manager, c.Colour = r.str(), r.str(), r.u8()
		r.boolean()
		c.Founded, c.AI, c.Bankrupt = int(r.u32()), r.boolean(), r.u8()
	case srvCompanyUpd:
		c := g.company(r.u8())
		c.Name, c.Manager, c.Colour = r.str(), r.str(), r.u8()
		r.boolean()
		c.Bankrupt = r.u8()
	case srvCompanyDel:
		id := r.u8() + 1
		g.closed[id] = r.u8()
		if c := g.companies[id]; c != nil && g.onClosed != nil {
			go g.onClosed(id, fmt.Sprintf("%d/%d", g.info.Seed, c.Founded))
		}
		delete(g.companies, id)
	case srvCompanyEco:
		c := g.company(r.u8())
		c.Money, c.Loan, c.Income, c.Delivered = r.i64(), r.i64(), r.i64(), int(r.u16())
		c.Value, c.Rating = r.i64(), int(r.u16())
	case srvCompanyStat:
		c := g.company(r.u8())
		for i := range c.Vehicles {
			c.Vehicles[i] = r.u16()
		}
		for i := range c.Stations {
			c.Stations[i] = r.u16()
		}
	default:
		changed = false
	}
	g.mu.Unlock()
	if event != nil && g.onChat != nil {
		g.onChat(*event)
	}

	switch t {
	case srvChat:
		g.chat(r)
	case srvRcon:
		r.u16()
		line := r.str()
		g.jobMu.Lock()
		if g.job != nil {
			g.job.lines = append(g.job.lines, line)
		}
		g.jobMu.Unlock()
	case srvRconEnd:
		g.jobMu.Lock()
		if g.job != nil {
			close(g.job.done)
			g.job = nil
		}
		g.jobMu.Unlock()
	case srvScript:
		g.fromScript([]byte(r.str()))
	case srvConsole:
		origin, line := r.str(), r.str()
		if strings.Contains(line, "'OpenTTDAdmin'") || strings.Contains(line, "OpenTTDAdmin-map") || strings.Contains(line, "authorized_key") {
			break // the interface's own housekeeping
		}
		// The game announces every pause, whoever caused it.
		if i := strings.Index(line, "Game "); i >= 0 && strings.HasPrefix(line, "***") {
			switch text := line[i+5:]; {
			case strings.HasPrefix(text, "paused ("), strings.HasPrefix(text, "still paused ("):
				g.setPaused(true, strings.Contains(text, "manual"))
			case strings.HasPrefix(text, "unpaused"):
				g.setPaused(false, false)
			}
		}
		if m := playerConsole.FindStringSubmatch(line); m != nil {
			id, _ := strconv.ParseUint(m[1], 10, 32)
			g.mu.RLock()
			c := g.clients[uint32(id)]
			g.mu.RUnlock()
			if c != nil {
				g.onChat(ChatMessage{Kind: "command", Author: c.Name, Company: c.Company, Text: "rcon " + secretArg.ReplaceAllString(m[2], "${1}…"), client: c.ID})
			}
		}
		g.hub.broadcast("console", map[string]string{"origin": origin, "text": chatPassword.ReplaceAllString(line, "${1} …")})
	}
	if changed {
		g.publish()
	}
}

func companyNo(raw int) int {
	if raw >= 15 {
		return spectator
	}
	return raw + 1
}

func (g *Game) company(raw int) *Company {
	id := raw + 1
	c := g.companies[id]
	if c == nil {
		c = &Company{ID: id}
		g.companies[id] = c
	}
	return c
}

func (g *Game) chat(r *reader) {
	action, dest, id, text := r.u8(), r.u8(), r.u32(), r.str()
	g.mu.RLock()
	name, company := fmt.Sprintf("#%d", id), 0
	if c := g.clients[id]; c != nil {
		name, company = c.Name, c.Company
	}
	if id == 1 {
		name = "Server"
	}
	g.mu.RUnlock()
	// Joining, leaving and moving are reported by packets of their own.
	kinds := map[int]string{2: "server", 3: "chat", 4: "team", 5: "private", 6: "money", 10: "newcompany", 11: "kicked", 12: "chat"}
	k, ok := kinds[action]
	if !ok {
		return
	}
	_ = dest
	g.onChat(ChatMessage{Kind: k, Author: name, Company: company, Text: text, client: id})
}

// Snapshot is the state pushed to browsers.
type Snapshot struct {
	Game      GameInfo  `json:"game"`
	Clients   []Client  `json:"clients"`
	Companies []Company `json:"companies"`
}

func (g *Game) snapshot() Snapshot {
	g.mu.RLock()
	defer g.mu.RUnlock()
	s := Snapshot{Game: g.info, Clients: []Client{}, Companies: []Company{}}
	s.Game.Missing = g.missing != nil && !s.Game.Connected && g.missing()
	for _, c := range g.clients {
		s.Clients = append(s.Clients, *c)
	}
	for _, c := range g.companies {
		o := *c
		o.Open = g.isOpen != nil && g.isOpen(o.ID, fmt.Sprintf("%d/%d", g.info.Seed, o.Founded))
		if o.Powers = []string{}; g.powers != nil {
			o.Powers, o.helped = g.powers(o.ID, fmt.Sprintf("%d/%d", g.info.Seed, o.Founded))
		}
		s.Companies = append(s.Companies, o)
	}
	sort.Slice(s.Clients, func(i, j int) bool { return s.Clients[i].ID < s.Clients[j].ID })
	sort.Slice(s.Companies, func(i, j int) bool { return s.Companies[i].ID < s.Companies[j].ID })
	return s
}

func (g *Game) publish() { g.hub.markState() }

func (g *Game) connected() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.info.Connected
}

func (g *Game) failJob() {
	g.jobMu.Lock()
	defer g.jobMu.Unlock()
	if g.job != nil {
		close(g.job.done)
		g.job = nil
	}
}

// rcon runs one console command and returns its output.
func (g *Game) rcon(ctx context.Context, cmd string) ([]string, error) {
	if len(cmd) > 480 {
		return nil, errors.New("the command is too long")
	}
	g.rconMu.Lock()
	defer g.rconMu.Unlock()
	if !g.connected() {
		return nil, errOffline
	}
	j := &rconJob{done: make(chan struct{})}
	g.jobMu.Lock()
	g.job = j
	g.jobMu.Unlock()
	drop := func() {
		g.jobMu.Lock()
		if g.job == j {
			g.job = nil
		}
		g.jobMu.Unlock()
	}
	if g.onRcon != nil {
		g.onRcon(cmd)
	}
	if err := g.send(pkt(admRcon).str(cmd)); err != nil {
		drop()
		return nil, err
	}
	select {
	case <-j.done:
		if !g.connected() {
			return j.lines, errOffline
		}
		return j.lines, nil
	case <-time.After(20 * time.Second):
		drop()
		return nil, errors.New("the game server did not answer in time")
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
}

// quote makes a value safe as a single console argument.
func quote(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < 32 || c == 127 {
			return -1
		}
		return c
	}, s)
	s = strings.ReplaceAll(s, `\`, ``)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func (g *Game) say(from, target string, id int, text string) error {
	switch target {
	case "all":
		return g.send(pkt(admExtChat).str("Web").u16(2).str(from).str(text))
	case "company":
		return g.send(pkt(admChat).u8(4).u8(1).u32(uint32(id - 1)).str(from + ": " + text))
	case "client":
		return g.send(pkt(admChat).u8(5).u8(2).u32(uint32(id)).str(from + ": " + text))
	}
	return errors.New("unknown chat target")
}

// playerConsole is a command from the console of a player's game.
var playerConsole = regexp.MustCompile(`\[rcon\] Client-id (\d+) executed: (.*)`)

// setServer keeps a new name of the server, the game only tells it when the connection begins.
func (g *Game) setServer(name string) {
	g.mu.Lock()
	g.info.Server = name
	g.mu.Unlock()
	g.publish()
}

func (g *Game) setPaused(on, manual bool) {
	g.mu.Lock()
	changed, byHand := g.info.Paused != on, g.info.Manual != (on && manual)
	g.info.Paused, g.info.Manual = on, on && manual
	g.mu.Unlock()
	if changed {
		g.publish()
	}
	// Pauses for connecting players come and go all the time.
	if byHand && g.onChat != nil {
		g.onChat(ChatMessage{Kind: map[bool]string{true: "paused", false: "unpaused"}[on && manual]})
	}
}

// tell sends a private message to one player.
func (g *Game) tell(id uint32, text string) {
	if g.onTell != nil {
		g.onTell(id, text)
	}
	g.send(pkt(admChat).u8(5).u8(2).u32(id).str(text))
}

// announce writes to the chat as the server itself. Actions: 3 everyone, 4 a company, 5 one player.
func (g *Game) announce(action, dest int, id uint32, text string) error {
	return g.send(pkt(admChat).u8(action).u8(dest).u32(id).str(text))
}

// takeClosed returns the companies that ended since the last call.
func (g *Game) takeClosed() map[int]int {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.closed
	g.closed = map[int]int{}
	return out
}

func (g *Game) setKey(id uint32, key string) {
	g.mu.Lock()
	if c := g.clients[id]; c != nil {
		c.Key = key
	}
	g.mu.Unlock()
	g.publish()
}

// refreshCompanies asks for the newest figures instead of waiting for the weekly update.
func (g *Game) refreshCompanies() {
	time.AfterFunc(300*time.Millisecond, func() {
		for _, t := range []int{2, 3, 4} {
			g.send(pkt(admPoll).u8(t).u32(0xFFFFFFFF))
		}
	})
}

func (g *Game) fromScript(b []byte) {
	var m struct {
		ID    int
		Hello int
		Rows  []json.RawMessage
		End   bool
		Error *string

		Version int
	}
	if json.Unmarshal(b, &m) != nil {
		return
	}
	g.mu.Lock()
	news := !g.info.Script || m.Version >= 2 && !g.info.Styled || m.Version >= 3 && !g.info.Powers
	g.info.Script = true
	g.info.Styled = g.info.Styled || m.Version >= 2
	g.info.Powers = g.info.Powers || m.Version >= 3
	g.mu.Unlock()
	if news {
		g.publish()
	}
	g.scriptMu.Lock()
	defer g.scriptMu.Unlock()
	j := g.scriptJobs[m.ID]
	if j == nil {
		return
	}
	j.rows = append(j.rows, m.Rows...)
	if m.End {
		if m.Error != nil {
			j.err = *m.Error
		}
		delete(g.scriptJobs, m.ID)
		close(j.done)
		return
	}
	select {
	case j.alive <- struct{}{}:
	default:
	}
}

// script sends one request to the game script and waits for the complete answer.
func (g *Game) script(ctx context.Context, req map[string]any) ([]json.RawMessage, error) {
	j := &scriptJob{alive: make(chan struct{}, 1), done: make(chan struct{})}
	g.scriptMu.Lock()
	g.scriptID++
	id := g.scriptID
	g.scriptJobs[id] = j
	g.scriptMu.Unlock()
	defer func() {
		g.scriptMu.Lock()
		delete(g.scriptJobs, id)
		g.scriptMu.Unlock()
	}()
	req["id"] = id
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if err := g.send(pkt(admScript).str(string(b))); err != nil {
		return nil, err
	}
	for {
		select {
		case <-j.done:
			if j.err != "" {
				return nil, scriptError(j.err)
			}
			return j.rows, nil
		case <-j.alive:
		case <-time.After(15 * time.Second):
			return nil, scriptError("silent")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// watchScript finds out whether the game script runs in the current game.
func (g *Game) watchScript(ctx context.Context) {
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if s := g.snapshot().Game; s.Connected && !s.Script {
			g.send(pkt(admScript).str(`{"id":0,"op":"ping"}`))
		}
	}
}
