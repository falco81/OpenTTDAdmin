package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Access of players to companies. OpenTTD identifies players by a public key.

var errNoCompany = errors.New("the company does not exist")

var keyListHead = regexp.MustCompile(`^The authorized keys for company:(\d+) are:$`)

// companyKeys returns the keys that may join each company.
func (s *server) companyKeys(ctx context.Context) (map[int][]string, error) {
	out, err := s.game.rcon(ctx, "authorized_key list all")
	if err != nil {
		return nil, err
	}
	keys, company := map[int][]string{}, 0
	for _, l := range out {
		if m := keyListHead.FindStringSubmatch(l); m != nil {
			company, _ = strconv.Atoi(m[1])
			keys[company] = []string{}
		} else if strings.HasPrefix(l, "The authorized keys for ") {
			company = 0
		} else if k := hexKey.FindString(l); k != "" && company != 0 {
			keys[company] = append(keys[company], strings.ToUpper(k))
		}
	}
	return keys, nil
}

// clientKey asks the game for the key of a connected player. The console has no
// command for that, but it names the key when it has to be removed from a list
// that does not contain it.
func (s *server) clientKey(ctx context.Context, id uint32) (string, error) {
	out, err := s.game.rcon(ctx, fmt.Sprintf("authorized_key remove admin client:%d", id))
	if err != nil {
		return "", err
	}
	for _, l := range out {
		if k := hexKey.FindString(l); k != "" {
			if strings.HasPrefix(l, "Removed") {
				s.game.rcon(ctx, "authorized_key add admin "+k)
			}
			return strings.ToUpper(k), nil
		}
	}
	return "", errors.New("the player is no longer connected")
}

// rememberPlayer keeps the name that belongs to a key, so that access lists stay readable.
func (s *server) rememberPlayer(ctx context.Context, c Client) {
	key, err := s.clientKey(ctx, c.ID)
	if err != nil {
		return
	}
	s.game.setKey(c.ID, key)
	for _, p := range s.game.snapshot().Clients {
		if p.ID == c.ID {
			s.history.identify(p)
			s.rules.keepOut(ctx, p)
		}
	}
	if res, err := s.db.db.Exec(`INSERT INTO players (pubkey,name,seen) VALUES (?,?,?) ON DUPLICATE KEY UPDATE name=VALUES(name),seen=VALUES(seen)`, key, c.Name, time.Now().UTC()); err != nil {
		log.Printf("players: %v", err)
	} else if n, err := res.RowsAffected(); err == nil { // two when the row was there
		s.messages.mu.Lock()
		if _, known := s.messages.firsts[c.ID]; !known { // the game tells about a player more than once
			s.messages.firsts[c.ID] = n == 1
		}
		s.messages.mu.Unlock()
	}
	if err := s.syncOpen(ctx); err != nil {
		log.Printf("open companies: %v", err)
	}
}

type accessKey struct {
	Key    string     `json:"key"`
	Name   string     `json:"name"`
	Seen   *time.Time `json:"seen"`
	Online bool       `json:"online"`
	// Temporary access exists only because the company is open to everyone.
	Temporary bool `json:"temporary"`
}

func (s *server) describeKeys(keys []string) ([]accessKey, error) {
	rows, err := s.db.db.Query(`SELECT pubkey,name,seen FROM players`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[string]accessKey{}
	for rows.Next() {
		var k accessKey
		if err := rows.Scan(&k.Key, &k.Name, &k.Seen); err != nil {
			return nil, err
		}
		known[k.Key] = k
	}
	online := map[string]bool{}
	for _, c := range s.game.snapshot().Clients {
		online[c.Key] = true
	}
	out := []accessKey{}
	for _, key := range keys {
		k := known[key]
		k.Key, k.Online = key, online[key]
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *server) getAccess(w http.ResponseWriter, r *http.Request, _ *Admin) {
	id, _ := strconv.ParseUint(r.URL.Query().Get("client"), 10, 32)
	key, err := s.clientKey(r.Context(), uint32(id))
	if err != nil {
		fail(w, http.StatusNotFound, "no_player")
		return
	}
	all, err := s.companyKeys(r.Context())
	if err != nil {
		oops(w, err)
		return
	}
	in, temporary := []int{}, []int{}
	for c, keys := range all {
		if !slices.Contains(keys, key) {
			continue
		}
		short, err := s.temporaryKeys(c)
		if err != nil {
			oops(w, err)
			return
		}
		if short[key] {
			temporary = append(temporary, c)
		} else {
			in = append(in, c)
		}
	}
	reply(w, map[string]any{"key": key, "companies": in, "temporary": temporary})
}

func (s *server) changeKey(ctx context.Context, company int, key string, allow bool) error {
	cmd := "remove"
	if allow {
		cmd = "add"
	}
	out, err := s.game.rcon(ctx, fmt.Sprintf("authorized_key %s company:%d %s", cmd, company, key))
	if err == nil && strings.Contains(strings.Join(out, " "), "must enter") {
		err = errors.New(strings.Join(out, " "))
	}
	return err
}

func (s *server) postAccess(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Key         string
		Add, Remove []int
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Key = strings.ToUpper(strings.TrimSpace(in.Key))
	if len(in.Key) != 64 || !hexKey.MatchString(in.Key) {
		fail(w, http.StatusBadRequest, "bad_key")
		return
	}
	for _, c := range slices.Concat(in.Add, in.Remove) {
		if c < 1 || c > 15 {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
	}
	for _, c := range in.Add {
		if err := s.changeKey(r.Context(), c, in.Key, true); err != nil {
			oops(w, err)
			return
		}
		s.keepAccess(c, in.Key)
	}
	temporary := []int{}
	for _, c := range in.Remove {
		short, err := s.removeAccess(r.Context(), c, in.Key)
		if err != nil {
			oops(w, err)
			return
		}
		if short {
			temporary = append(temporary, c)
		}
	}
	name := in.Key[:12] + "…"
	if k, err := s.describeKeys([]string{in.Key}); err == nil && k[0].Name != "" {
		name = k[0].Name
	}
	s.log(a, "access", "%s: + %v, − %v", name, in.Add, in.Remove)
	// Changes run as game commands, give them a moment to show up in the lists.
	time.Sleep(300 * time.Millisecond)
	reply(w, map[string]any{"ok": true, "temporary": temporary})
}

// Company passwords. OpenTTD 15 removed its own, so they are kept here and players
// enter them in the chat of the game.

type companyPassword struct {
	Password string    `json:"password"`
	Author   string    `json:"author"`
	Updated  time.Time `json:"updated"`
}

var validCompanyPassword = regexp.MustCompile(`^\S{4,32}$`)

// companyEra tells a company from a later one that uses the same number.
func (s *server) companyEra(id int) (string, bool) {
	snap := s.game.snapshot()
	for _, c := range snap.Companies {
		if c.ID == id {
			return fmt.Sprintf("%d/%d", snap.Game.Seed, c.Founded), true
		}
	}
	return "", false
}

func (s *server) companyPassword(id int) (*companyPassword, error) {
	era, ok := s.companyEra(id)
	if !ok {
		return nil, nil
	}
	p := &companyPassword{}
	err := s.db.db.QueryRow(`SELECT password,author,updated FROM company_passwords WHERE company=? AND era=?`, id, era).Scan(&p.Password, &p.Author, &p.Updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func (s *server) setCompanyPassword(id int, password, author string) error {
	era, ok := s.companyEra(id)
	if !ok {
		return errNoCompany
	}
	if password == "" {
		_, err := s.db.db.Exec(`DELETE FROM company_passwords WHERE company=? AND era=?`, id, era)
		return err
	}
	_, err := s.db.db.Exec(`REPLACE INTO company_passwords (company,era,password,author,updated) VALUES (?,?,?,?,?)`, id, era, password, author, time.Now().UTC())
	return err
}

func (s *server) forgetCompany(id int, era string) {
	s.db.db.Exec(`DELETE FROM company_passwords WHERE company=? AND era=?`, id, era)
	s.forgetOpen(id, era)
	s.rules.forget(openCompany{id, era})
}

func (s *server) postCompanyPassword(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Company          int
		Password, Repeat string
		Lock             bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Password != in.Repeat {
		fail(w, http.StatusBadRequest, "passwords_differ")
		return
	}
	if in.Password != "" && !validCompanyPassword.MatchString(in.Password) {
		fail(w, http.StatusBadRequest, "bad_company_password")
		return
	}
	if _, ok := s.companyEra(in.Company); !ok {
		fail(w, http.StatusNotFound, "no_company")
		return
	}
	if err := s.setCompanyPassword(in.Company, in.Password, a.Name); err != nil {
		oops(w, err)
		return
	}
	s.log(a, map[bool]string{true: "company_password", false: "company_no_password"}[in.Password != ""], "company %d", in.Company)
	if in.Lock {
		if _, err := s.dropKeys(r.Context(), in.Company); err != nil {
			oops(w, err)
			return
		}
	}
	reply(w, map[string]bool{"ok": true})
}

// chatCommand handles what players type as !join and !password. It reports whether
// the message was a command, which must then not appear in the chat history.
func (s *server) chatCommand(m ChatMessage) bool {
	if m.Kind != "chat" && m.Kind != "team" && m.Kind != "private" || !strings.HasPrefix(m.Text, "!") {
		return false
	}
	f := strings.Fields(m.Text)
	cmd := strings.ToLower(f[0])
	if cmd != "!join" && cmd != "!password" && cmd != "!help" && !slices.Contains(staffCommands, cmd) && !s.rules.command(cmd) {
		return false
	}
	// The history shows the command, but never a password.
	entry := m
	entry.Kind = "command"
	if cmd == "!join" || cmd == "!password" {
		entry.Text = cmd
		if len(f) == 3 && cmd == "!join" {
			entry.Text += " " + f[1]
		}
		if len(f) > 1 {
			entry.Text += " …"
		}
	}
	s.history.line(&entry)
	s.history.store(entry)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		lines := s.runChatCommand(ctx, m, cmd, f[1:])
		for _, l := range lines {
			s.game.tell(m.client, l)
		}
		if m.Kind == "chat" && !strings.Contains(strings.Join(lines, " "), "veryone could read") {
			s.rules.hintPrivate(m.client, cmd, len(f) > 1)
		}
	}()
	return true
}

const (
	helpJoin     = "Join a company: !join NUMBER PASSWORD"
	helpPassword = "Set the password of your company: !password NEW NEW"
	helpPrivate  = "Keep the password private: press Ctrl+Shift+Enter to write to the server only."
)

func (s *server) runChatCommand(ctx context.Context, m ChatMessage, cmd string, args []string) []string {
	var who Client
	for _, c := range s.game.snapshot().Clients {
		if c.ID == m.client {
			who = c
		}
	}
	if who.ID == 0 {
		return nil
	}
	public := m.Kind == "chat"
	if s.rules.command(cmd) {
		return s.rules.runCommand(ctx, who, cmd, strings.TrimSpace(strings.TrimPrefix(m.Text, strings.Fields(m.Text)[0])))
	}
	if slices.Contains(staffCommands, cmd) {
		_, rest, _ := strings.Cut(strings.TrimSpace(m.Text), " ")
		return s.runStaffCommand(ctx, who, cmd, strings.TrimSpace(rest))
	}
	switch cmd {
	case "!join":
		if len(args) != 2 {
			return []string{helpJoin, helpPrivate}
		}
		id, _ := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
		key := "join:" + who.IP
		if s.limit.blocked(key) {
			return []string{"Too many attempts. Try again in 10 minutes."}
		}
		p, err := s.companyPassword(id)
		if err != nil {
			log.Printf("company password: %v", err)
			return []string{"This does not work right now."}
		}
		if p == nil || p.Password != args[1] {
			s.limit.fail(key)
			s.db.addAudit(who.Name, "player_join_failed", fmt.Sprintf("company %d from %s", id, who.IP))
			return []string{"The company number or the password is wrong."}
		}
		s.limit.clear(key)
		if _, err := s.game.rcon(ctx, fmt.Sprintf("authorized_key add company:%d client:%d", id, who.ID)); err != nil {
			return []string{"This does not work right now."}
		}
		s.keepAccess(id, who.Key)
		if who.Company != id {
			s.game.rcon(ctx, fmt.Sprintf("move %d %d", who.ID, id))
		}
		s.db.addAudit(who.Name, "player_join", fmt.Sprintf("company %d from %s", id, who.IP))
		out := []string{"Welcome. From now on you can join this company without the password."}
		if public {
			out = append(out, "Everyone could read the password. Change it: press Ctrl+Shift+Enter and type !password NEW NEW")
		}
		return out
	case "!password":
		switch {
		case who.Company < 1 || who.Company > 15:
			return []string{"You are not in a company.", helpJoin}
		case public:
			return []string{"Nothing was changed, because everyone could read this. Press Ctrl+Shift+Enter to write to the server only."}
		case len(args) != 2:
			return []string{helpPassword}
		case args[0] != args[1]:
			return []string{"The two passwords differ. Nothing was changed."}
		case !validCompanyPassword.MatchString(args[0]):
			return []string{"Use 4 to 32 characters without spaces."}
		}
		if err := s.setCompanyPassword(who.Company, args[0], who.Name); err != nil {
			log.Printf("company password: %v", err)
			return []string{"This does not work right now."}
		}
		s.db.addAudit(who.Name, "player_password", fmt.Sprintf("company %d", who.Company))
		return []string{"The password of your company was changed."}
	}
	help := []string{helpJoin, helpPassword, helpPrivate}
	switch {
	case s.roleOf(who.Key) == roleAdmin:
		help = append(append(help, staffHelp...), `Any command of the server: open the console of your game and write rcon * "command"`)
	case s.mayCommand(who.Key):
		help = append(help, staffHelp...)
	}
	return append(help, s.rules.commandHelp()...)
}

// Changes inside a company are carried out by a small game script, because the
// console of the game cannot do them.

type scriptError string

func (e scriptError) Error() string { return string(e) }

func (s *server) script(ctx context.Context, company int, op string, more map[string]any) ([]json.RawMessage, error) {
	if !s.game.snapshot().Game.Script {
		return nil, scriptError("not_running")
	}
	req := map[string]any{"op": op, "company": company}
	for k, v := range more {
		req[k] = v
	}
	return s.game.script(ctx, req)
}

func scriptFail(w http.ResponseWriter, err error) {
	var e scriptError
	if !errors.As(err, &e) {
		oops(w, err)
		return
	}
	switch e {
	case "not_running":
		fail(w, http.StatusConflict, "editing_off")
	case "no_company", "no_vehicle", "not_in_depot", "silent", "not_available", "needs_company", "bad_tile":
		fail(w, http.StatusConflict, "script_"+string(e))
	default:
		code := strings.ToLower(string(e))
		for known, short := range map[string]string{"err_name_is_not_unique": "name_taken", "err_not_enough_cash": "no_cash", "err_precondition_failed": "bad_value"} {
			if code == known {
				fail(w, http.StatusConflict, short)
				return
			}
		}
		failDetail(w, http.StatusConflict, "refused", string(e))
	}
}

func (s *server) getCompany(w http.ResponseWriter, r *http.Request, _ *Admin) {
	id, _ := strconv.Atoi(r.URL.Query().Get("id"))
	if _, ok := s.companyEra(id); !ok {
		fail(w, http.StatusNotFound, "no_company")
		return
	}
	all, err := s.companyKeys(r.Context())
	if err != nil {
		oops(w, err)
		return
	}
	keys, err := s.describeKeys(all[id])
	if err != nil {
		oops(w, err)
		return
	}
	short, err := s.temporaryKeys(id)
	if err != nil {
		oops(w, err)
		return
	}
	for i := range keys {
		keys[i].Temporary = short[keys[i].Key]
	}
	pw, err := s.companyPassword(id)
	if err != nil {
		oops(w, err)
		return
	}
	open, err := s.isOpen(id)
	if err != nil {
		oops(w, err)
		return
	}
	out := map[string]any{"id": id, "keys": keys, "password": pw, "open": open}
	if rows, err := s.script(r.Context(), id, "detail", nil); err == nil && len(rows) == 1 {
		out["detail"] = rows[0]
	}
	reply(w, out)
}

type companyChange struct {
	Name, Manager    *string
	Colour1, Colour2 *int
	Balance, Loan    *int64
	MaxLoan          *int64 `json:"max_loan"`
	Renew            *bool
	RenewMonths      *int   `json:"renew_months"`
	RenewMoney       *int64 `json:"renew_money"`
}

func (c *companyChange) valid() bool {
	text := func(p *string) bool {
		if p == nil {
			return true
		}
		*p = cleanText(*p)
		return *p != "" && utf8.RuneCountInString(*p) <= 31
	}
	in := func(p *int64, lo, hi int64) bool { return p == nil || *p >= lo && *p <= hi }
	small := func(p *int, lo, hi int) bool { return p == nil || *p >= lo && *p <= hi }
	return text(c.Name) && text(c.Manager) && small(c.Colour1, 0, 15) && small(c.Colour2, 0, 15) &&
		in(c.Balance, -1e15, 1e15) && in(c.Loan, 0, 2e9) && (c.Loan == nil || *c.Loan%10000 == 0) && in(c.MaxLoan, -1, 2e9) &&
		small(c.RenewMonths, -12, 12) && in(c.RenewMoney, 0, 2e6)
}

func (s *server) postCompany(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		ID     int
		Change companyChange
	}
	if !readJSON(w, r, &in) {
		return
	}
	c := in.Change
	if !c.valid() {
		fail(w, http.StatusBadRequest, "bad_value")
		return
	}
	var done []string
	var err error
	set := func(op string, isSet bool, value func() any) {
		if err != nil || !isSet {
			return
		}
		if _, err = s.script(r.Context(), in.ID, op, map[string]any{"value": value()}); err == nil {
			if t := fmt.Sprintf("%s = %v", op, value()); !slices.Contains(done, t) {
				done = append(done, t)
			}
		}
	}
	set("name", c.Name != nil, func() any { return *c.Name })
	set("manager", c.Manager != nil, func() any { return *c.Manager })
	set("colour1", c.Colour1 != nil, func() any { return *c.Colour1 })
	set("colour2", c.Colour2 != nil, func() any { return *c.Colour2 })
	set("max_loan", c.MaxLoan != nil, func() any { return *c.MaxLoan })
	// Paying a loan back needs money and taking one brings some, so the balance is set around it.
	set("balance", c.Balance != nil, func() any { return *c.Balance })
	set("loan", c.Loan != nil, func() any { return *c.Loan })
	set("balance", c.Balance != nil && c.Loan != nil, func() any { return *c.Balance })
	set("renew", c.Renew != nil, func() any { return *c.Renew })
	set("renew_months", c.RenewMonths != nil, func() any { return *c.RenewMonths })
	set("renew_money", c.RenewMoney != nil, func() any { return *c.RenewMoney })
	if len(done) > 0 {
		s.log(a, "edit_company", "company %d: %s", in.ID, strings.Join(done, ", "))
		s.game.refreshCompanies()
	}
	if err != nil {
		scriptFail(w, err)
		return
	}
	reply(w, map[string]bool{"ok": true})
}

func (s *server) getVehicles(w http.ResponseWriter, r *http.Request, _ *Admin) {
	id, _ := strconv.Atoi(r.URL.Query().Get("company"))
	rows, err := s.script(r.Context(), id, "vehicles", nil)
	if err != nil {
		scriptFail(w, err)
		return
	}
	if rows == nil {
		rows = []json.RawMessage{}
	}
	reply(w, rows)
}

func (s *server) postVehicle(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Company, Vehicle int
		All              bool
		Action, Name     string
	}
	if !readJSON(w, r, &in) {
		return
	}
	allowed := []string{"start", "stop", "depot", "sell"}
	req := map[string]any{"action": in.Action, "vehicle": in.Vehicle}
	op, what := "vehicle", fmt.Sprintf("vehicle %d", in.Vehicle)
	if in.All {
		op, what = "all_vehicles", "all vehicles"
	} else {
		allowed = append(allowed, "name")
	}
	in.Name = cleanText(in.Name)
	if !slices.Contains(allowed, in.Action) || in.Action == "name" && (in.Name == "" || utf8.RuneCountInString(in.Name) > 31) {
		fail(w, http.StatusBadRequest, "bad_value")
		return
	}
	req["value"] = in.Name
	if _, err := s.script(r.Context(), in.Company, op, req); err != nil {
		scriptFail(w, err)
		return
	}
	s.log(a, "vehicle", "company %d, %s: %s %s", in.Company, what, in.Action, in.Name)
	reply(w, map[string]bool{"ok": true})
}

// enableEditing saves the running game, adds the game script to the copy and loads
// that. OpenTTD offers no way to start a script in a game that already runs.
func (s *server) enableEditing(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(s.cfg.OpenTTDDir, "game", scriptName, "main.nut")); err != nil {
		return errors.New("the game script is not installed, run ./install --upgrade")
	}
	if _, err := s.game.rcon(ctx, "rescan_game"); err != nil {
		return err
	}
	from, err := s.saveBeforeLoad(ctx)
	if err != nil {
		return err
	}
	if err := attachScript(from, filepath.Join(s.saveDir(false), loadSlot+".sav")); err != nil {
		return err
	}
	return s.loadFromSlot(ctx)
}

func (s *server) postEditing(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct{}
	if !readJSON(w, r, &in) {
		return
	}
	// A game keeps the script it was loaded with. After an update of OpenTTDAdmin it may be an older one.
	if s.game.snapshot().Game.Powers {
		reply(w, map[string]bool{"ok": true})
		return
	}
	if s.mods.changing(w) {
		return
	}
	s.log(a, "enable_editing", "")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 170*time.Second)
	defer cancel()
	if err := s.enableEditing(ctx); err != nil {
		if errors.Is(err, errOtherScript) {
			fail(w, http.StatusConflict, "other_script")
			return
		}
		loadFail(w, err)
		return
	}
	for i := 0; i < 90 && !s.game.snapshot().Game.Powers; i++ {
		time.Sleep(time.Second)
	}
	if !s.game.snapshot().Game.Powers {
		fail(w, http.StatusConflict, "script_silent")
		return
	}
	reply(w, map[string]bool{"ok": true})
}
