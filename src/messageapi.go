package main

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

/* ---- the originals ---- */

// art splits a picture of characters into pieces by colour. The second list has a letter for the
// colour of every character, a space continues the one before.
func art(rows, paint []string) (out [][]msgPiece) {
	names := map[byte]string{'k': "black", 'g': "gray", 'r': "red", 'b': "blue", 'n': "brown", 'o': "orange", 'y': "gold", 'e': "green", 'p': "purple", 'l': "ltblue", 's': "silver"}
	for i, row := range rows {
		line, colour, start := []msgPiece{}, "", 0
		for x := range len(row) {
			c := colour
			if x < len(paint[i]) && paint[i][x] != ' ' {
				c = names[paint[i][x]]
			}
			if c != colour {
				if x > start {
					line = append(line, msgPiece{row[start:x], colour, "m"})
				}
				colour, start = c, x
			}
		}
		out = append(out, append(line, msgPiece{row[start:], colour, "m"}))
	}
	return out
}

func single(text, colour, font string) []msgPiece {
	return []msgPiece{{Text: text, Colour: colour, Font: font}}
}

func builtinTemplates() []*msgTemplate {
	rail := single(strings.Repeat("=", 46), "brown", "m")
	line := single(strings.Repeat("-", 46), "", "m")
	slashes := single(strings.TrimSpace(strings.Repeat("/ ", 23)), "red", "m")
	message, server, blank := single("{text}", "", "b"), single("{server}", "", ""), []msgPiece{}
	icon := func(n int) string { return string(msgIcons[n]) }
	join := func(parts ...any) (out [][]msgPiece) {
		for _, p := range parts {
			switch v := p.(type) {
			case []msgPiece:
				out = append(out, v)
			case [][]msgPiece:
				out = append(out, v...)
			}
		}
		return out
	}
	train := art([]string{
		`        o  O  O                               `,
		`      o     ____     __________   __________  `,
		`    ][  __n_|[]|_   |[] [] [] |  |[] [] [] |  `,
		`   _||_|_______|_|__|_________|__|_________|  `,
		`  /_oo_OOOO_oo_|    oo      oo    oo      oo  `,
	}, []string{
		`g`, `g     g     r        b`, `r                   b`, `r                   b`, `r                   b`,
	})
	city := art([]string{
		`                                  __|__       `,
		`        _                  --o--o--(_)--o--o--`,
		`      _| |_    _                              `,
		`  _  |     |__| |_     ____      ______       `,
		` | |_| [] [] [] [] |__| [] |____|[][][]|__    `,
	}, []string{`l`, `g                  b`, `g`, `g                      r`, `g                      r`})
	city[0][0].Colour = "blue"
	trophy := art([]string{
		`   ___________   `,
		`  '._==_==_=_.'  `,
		`  .-\:      /-.  `,
		` | (|:.     |) | `,
		`  '-|:.     |-'  `,
		`    \::.    /    `,
		`     '::. .'     `,
		`       ) (       `,
		`     _.' '._     `,
	}, []string{`y`, `y`, `y`, `y`, `y`, `y`, `y`, `n`, `n`})
	tree := art([]string{
		`         *         `,
		`        /o\        `,
		`       /_*_\       `,
		`      / o   \      `,
		`     /__*__o_\     `,
		`    /  o   *  \    `,
		`   /_____o_____\   `,
		`        |_|        `,
	}, []string{`y`, `e        re`, `e        ye`, `e       re`, `e       y  re`, `e      r   ye`, `e        re`, `n`})
	return []*msgTemplate{
		{Builtin: "train", Lines: join(train, rail, blank, message, blank, server)},
		{Builtin: "front", Lines: join(single("{server}", "red", "b"), line, single(icon(1)+"   EXTRA EDITION   "+icon(1), "", ""), line, blank, message)},
		{Builtin: "icons", Lines: join([]msgPiece{{icon(1) + "    ", "red", ""}, {icon(2) + "    ", "blue", ""}, {icon(3) + "    ", "orange", ""}, {icon(4) + "    ", "brown", ""}, {icon(5), "", ""}}, blank, message, blank, server)},
		{Builtin: "city", Lines: join(city, rail, blank, message, blank, server)},
		{Builtin: "banner", Lines: join(banner("OPENTTD", "red"), rail, blank, message, blank, server)},
		{Builtin: "warning", Lines: join(slashes, blank, single("WARNING", "red", "b"), message, blank, slashes)},
		{Builtin: "trophy", Lines: join(trophy, blank, message, blank, server)},
		{Builtin: "tree", Lines: join(tree, blank, message, blank, server)},
		{Builtin: "plain", Lines: join(message)},
	}
}

// Letters of five rows. The web interface makes the same ones for any text.
var bannerLetters = map[rune][]string{
	'O': {" ## ", "#  #", "#  #", "#  #", " ## "}, 'P': {"### ", "#  #", "### ", "#   ", "#   "}, 'E': {"####", "#   ", "### ", "#   ", "####"},
	'N': {"#   #", "##  #", "# # #", "#  ##", "#   #"}, 'T': {"#####", "  #  ", "  #  ", "  #  ", "  #  "}, 'D': {"### ", "#  #", "#  #", "#  #", "### "},
}

func banner(word, colour string) (out [][]msgPiece) {
	for row := range 5 {
		parts := []string{}
		for _, c := range word {
			parts = append(parts, bannerLetters[c][row])
		}
		out = append(out, single(strings.Join(parts, "  "), colour, "m"))
	}
	return out
}

// builtinRules have no texts, the web interface offers them in the language of the administrator.
func builtinRules(ids map[string]string, lang string) []*msgRule {
	r := func(event, via, to, template string, more func(*msgRule)) *msgRule {
		e := msgEventOf(event)
		x := &msgRule{Event: event, Via: via, To: to, Template: ids[template], Texts: []string{}, Days: []int{}, Delay: e.Delay, MinPlayers: 0}
		if e.Number != nil {
			x.Number = e.Number[0]
		}
		if more != nil {
			more(x)
		}
		return x
	}
	sent := func(x *msgRule) { x.Enabled, x.Texts = true, []string{ruleEventText(x.Event, lang)} } // the rule behind them is off
	return []*msgRule{
		r("player_first", "window", "player", "train", nil),
		r("player_joined", "chat", "player", "train", nil),
		r("player_left", "chat", "all", "plain", nil),
		r("players_online", "news", "all", "icons", nil),
		r("chat_word", "chat", "player", "plain", func(x *msgRule) { x.Words = "!rules, !pravidla" }),
		r("company_new", "news", "all", "city", nil),
		r("company_value", "news", "all", "trophy", nil),
		r("company_vehicles", "news", "all", "icons", nil),
		r("company_leader", "news", "all", "trophy", nil),
		r("company_debt", "window", "company", "warning", nil),
		r("company_bankrupt", "news", "all", "front", nil),
		r("company_closed", "chat", "all", "plain", nil),
		r("company_opened", "news", "all", "city", nil),
		r("company_claimed", "news", "all", "city", nil),
		r("company_expired", "chat", "all", "plain", nil),
		r("new_year", "news", "all", "front", nil),
		r("year_reached", "news", "all", "front", nil),
		r("town_population", "news", "all", "city", nil),
		r("contest_start", "news", "all", "trophy", sent),
		r("contest_end", "news", "all", "trophy", sent),
		r("map_change", "news", "all", "warning", sent),
		r("interval", "chat", "all", "plain", func(x *msgRule) { x.Minutes, x.MinPlayers = 60, 1 }),
		r("daily", "news", "all", "icons", func(x *msgRule) { x.Time, x.MinPlayers = "20:00", 1 }),
		r("calendar", "news", "all", "tree", func(x *msgRule) { x.Time, x.Date = "18:00", "12-24" }),
		r("server_stop", "news", "all", "warning", nil),
		r("server_slow", "chat", "all", "plain", func(x *msgRule) { x.Cooldown = 60 }),
		r("paused", "chat", "all", "plain", nil),
		r("unpaused", "chat", "all", "plain", nil),
	}
}

// seed adds the original templates that are missing and, the first time, the messages.
func (m *messages) seed(rules bool) error {
	db, ids := m.srv.db, map[string]string{}
	have, err := msgItems[msgTemplate](db, "message_templates")
	if err != nil {
		return err
	}
	for _, t := range builtinTemplates() {
		t.ID = newID()
		for _, h := range have {
			if h.Builtin == t.Builtin {
				t.ID = h.ID
			}
		}
		ids[t.Builtin] = t.ID
		if slices.ContainsFunc(have, func(h *msgTemplate) bool { return h.ID == t.ID }) {
			continue
		}
		if err := db.saveMsgItem("message_templates", t.ID, t); err != nil {
			return err
		}
	}
	if !rules {
		return nil
	}
	old, err := msgItems[msgRule](db, "message_rules")
	if err != nil || len(old) > 0 {
		return err
	}
	for _, r := range builtinRules(ids, m.rulesLang()) {
		r.ID = newID()
		if err := db.saveMsgItem("message_rules", r.ID, r); err != nil {
			return err
		}
	}
	return nil
}

// seedNew adds the messages of events that did not exist before.
func (m *messages) seedNew(events ...string) error {
	have, err := msgItems[msgTemplate](m.srv.db, "message_templates")
	if err != nil {
		return err
	}
	ids := map[string]string{}
	for _, t := range have {
		ids[t.Builtin] = t.ID
		if ids["plain"] == "" {
			ids["plain"] = t.ID
		}
	}
	for _, r := range builtinRules(ids, m.rulesLang()) {
		if !slices.Contains(events, r.Event) {
			continue
		}
		if r.Template == "" {
			r.Template = ids["plain"]
		}
		r.ID = newID()
		if err := m.srv.db.saveMsgItem("message_rules", r.ID, r); err != nil {
			return err
		}
	}
	return nil
}

/* ---- web interface ---- */

func (s *server) getMessages(w http.ResponseWriter, r *http.Request, _ *Admin) {
	list, err := s.db.msgLog(60)
	if err != nil {
		oops(w, err)
		return
	}
	now := time.Now()
	s.messages.mu.RLock()
	defer s.messages.mu.RUnlock()
	reply(w, map[string]any{"templates": s.messages.templates, "rules": s.messages.rules, "log": list, "events": msgEvents,
		"vars": generalVars, "rulesText": s.rules.text(), "colours": msgColours, "now": now.Format("15:04"), "zone": now.Format("MST")})
}

// sample are values for a trial, from the running game where it has them.
func (m *messages) sample(r *msgRule) (map[string]string, int) {
	s := m.srv.game.snapshot()
	v := map[string]string{"player": "Alice", "company": "Alice Transport", "previous": "Bob Transport", "town": "Springfield"}
	list, id := []*seenCompany{}, 0
	for _, c := range s.Companies {
		list = append(list, &seenCompany{Company: c})
	}
	for k, x := range ranking(list) {
		v[k] = x
	}
	if len(list) > 0 {
		v["company"], id = list[0].Name, list[0].ID
	}
	if len(list) > 1 {
		v["previous"] = list[1].Name
	}
	if p := people(s); len(p) > 0 {
		v["player"] = p[0].Name
	}
	switch r.Event {
	case "company_value", "company_leader":
		v["value"] = pounds(max(1, r.Number))
	case "server_slow":
		v["value"] = "50 %"
	case "company_opened", "company_expired":
		v["value"] = "7"
	case "map_change":
		v["value"] = "10"
	case "contest_start", "contest_end":
		en := m.srv.rules.current().Lang != "cs"
		v["contest"], v["value"] = contestName(0, map[bool]string{true: "en", false: "cs"}[en]), time.Now().AddDate(0, 0, 7).Format("2006-01-02 15:04")
	default:
		v["value"] = thousands(digits(r.Number))
	}
	return v, id
}

func digits(n int64) string { return strings.TrimPrefix(pounds(n), "£") }

func messageFail(w http.ResponseWriter, err error) {
	var c codeError
	var u scriptError
	switch {
	case errors.As(err, &c):
		fail(w, http.StatusConflict, string(c))
	case errors.As(err, &u):
		scriptFail(w, err)
	default:
		oops(w, err)
	}
}

func (s *server) postMessages(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Action, ID         string
		Template           *msgTemplate
		Rule               *msgRule
		Via, To, Text, Use string
		Align              string
		Vars               map[string]string
		Client             uint32
		Company            int
	}
	if !readJSON(w, r, &in) {
		return
	}
	m := &s.messages
	out := map[string]any{"ok": true}
	var err error
	switch in.Action {
	case "preview": // the same as in the game, with values from the browser
		vars := map[string]string{}
		for k, v := range in.Vars {
			vars[k] = cleanMessage(v)
		}
		vars["rules"] = s.rules.text()
		if utf8.RuneCountInString(in.Text) > maxMessageText || !slices.Contains(msgAligns, in.Align) {
			fail(w, http.StatusBadRequest, "bad_request")
			return
		}
		vars["text"] = fill(cleanMessage(in.Text), vars)
		shown := [][][]msgPiece{}
		rows, err := pcFonts.layout(m.template(in.Use), vars, in.Via, in.Align)
		if err != nil {
			messageFail(w, err)
			return
		}
		for _, p := range rows {
			shown = append(shown, shownRows(p))
		}
		reply(w, map[string]any{"pages": shown})
		return
	case "send":
		out["fallback"], err = m.sendNow(r, a, in.Via, in.To, in.Use, in.Align, in.Text, in.Client, in.Company)
	case "template":
		if in.Template == nil {
			err = codeError("bad_request")
			break
		}
		if err = in.Template.check(); err != nil {
			break
		}
		m.mu.RLock()
		known := slices.ContainsFunc(m.templates, func(t *msgTemplate) bool { return t.ID == in.Template.ID })
		full := len(m.templates) >= maxTemplates
		m.mu.RUnlock()
		if !known {
			if full {
				err = codeError("msg_many")
				break
			}
			in.Template.ID, in.Template.Builtin = newID(), ""
			if in.Template.Name == "" {
				err = codeError("msg_name")
				break
			}
		}
		out["id"] = in.Template.ID
		if err = s.db.saveMsgItem("message_templates", in.Template.ID, in.Template); err == nil {
			s.log(a, "message_template", "%s", in.Template.title())
		}
	case "template_delete":
		m.mu.RLock()
		i := slices.IndexFunc(m.templates, func(t *msgTemplate) bool { return t.ID == in.ID })
		used, last := slices.ContainsFunc(m.rules, func(r *msgRule) bool { return r.Enabled && r.Template == in.ID && r.Via != "chat" }), len(m.templates) == 1
		title := ""
		if i >= 0 {
			title = m.templates[i].title()
		}
		m.mu.RUnlock()
		if used || last {
			err = codeError("msg_used")
			break
		}
		if _, err = s.db.db.Exec(`DELETE FROM message_templates WHERE id=?`, in.ID); err == nil {
			s.log(a, "message_template_delete", "%s", title)
		}
	case "template_original": // gives one original back its first look, or adds the missing ones
		if in.ID == "" {
			err = m.seed(false)
			break
		}
		m.mu.RLock()
		var t *msgTemplate
		for _, x := range m.templates {
			for _, b := range builtinTemplates() {
				if x.ID == in.ID && x.Builtin == b.Builtin {
					t = &msgTemplate{ID: x.ID, Name: x.Name, Builtin: b.Builtin, Lines: b.Lines}
				}
			}
		}
		m.mu.RUnlock()
		if t == nil {
			err = codeError("bad_request")
			break
		}
		err = s.db.saveMsgItem("message_templates", t.ID, t)
	case "rule":
		if in.Rule == nil {
			err = codeError("bad_request")
			break
		}
		if err = in.Rule.check(); err != nil {
			break
		}
		m.mu.RLock()
		known := slices.ContainsFunc(m.rules, func(r *msgRule) bool { return r.ID == in.Rule.ID })
		full := len(m.rules) >= maxRules
		m.mu.RUnlock()
		if !known {
			if full {
				err = codeError("msg_many")
				break
			}
			in.Rule.ID = newID()
		}
		out["id"] = in.Rule.ID
		if err = s.db.saveMsgItem("message_rules", in.Rule.ID, in.Rule); err == nil {
			s.log(a, "message_rule", "%s: %s", in.Rule.Event, map[bool]string{true: "on", false: "off"}[in.Rule.Enabled])
		}
	case "rule_delete":
		if _, err = s.db.db.Exec(`DELETE FROM message_rules WHERE id=?`, in.ID); err == nil {
			s.log(a, "message_rule_delete", "%s", in.ID)
		}
	case "test":
		if in.Rule == nil {
			err = codeError("bad_request")
			break
		}
		if err = in.Rule.check(); err != nil {
			break
		}
		h := happened{client: in.Client}
		h.vars, h.company = m.sample(in.Rule)
		if in.Client != 0 { // only one player sees the trial
			in.Rule.To = "player"
			if in.Rule.Via == "news" {
				in.Rule.Via = "window"
			}
		} else if in.Rule.To == "player" || in.Rule.To == "company" && h.company == 0 {
			err = codeError("msg_nobody")
			break
		}
		out["fallback"], err = m.send(r.Context(), in.Rule, h, a.Name)
	case "clear":
		_, err = s.db.db.Exec(`DELETE FROM message_log`)
	default:
		err = codeError("bad_request")
	}
	if err != nil {
		messageFail(w, err)
		return
	}
	if in.Action != "send" && in.Action != "test" {
		if err := m.reload(); err != nil {
			oops(w, err)
			return
		}
		s.hub.broadcast("messages", nil)
	}
	reply(w, out)
}

func (t *msgTemplate) title() string {
	if t.Name != "" {
		return t.Name
	}
	return t.Builtin
}

func (m *messages) sendNow(r *http.Request, a *Admin, via, to, template, align, text string, client uint32, company int) (string, error) {
	texts, err := cleanTexts([]string{text})
	if err != nil {
		return "", err
	}
	if len(texts) == 0 {
		return "", codeError("msg_empty")
	}
	s := m.srv.game.snapshot()
	vars := m.vars(s, nil)
	o := outgoing{via: via, template: template, align: align, text: fill(texts[0], vars), vars: vars}
	e := &msgEntry{Admin: a.Name, Via: via, To: "all", Text: o.text}
	switch to {
	case "all":
	case "player":
		i := slices.IndexFunc(s.Clients, func(c Client) bool { return c.ID == client })
		if i < 0 {
			return "", codeError("msg_nobody")
		}
		o.clients, e.To = []uint32{client}, s.Clients[i].Name
	case "company":
		i := slices.IndexFunc(s.Companies, func(c Company) bool { return c.ID == company })
		if i < 0 {
			return "", codeError("no_company")
		}
		o.company, e.To = company, s.Companies[i].Name
	default:
		return "", codeError("bad_request")
	}
	if !slices.Contains([]string{"news", "window", "chat"}, via) || !slices.Contains(msgAligns, align) || via == "news" && to == "player" {
		return "", codeError("bad_request")
	}
	if e.Fallback, err = m.deliver(r.Context(), o); err != nil {
		e.Error = err.Error()
	}
	m.record(e)
	return e.Fallback, err
}
