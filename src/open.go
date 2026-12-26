package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Open companies. The game knows "allow any client", but only a player inside the company can set
// it, not the server. Therefore every connected player gets access to an open company by key, which
// also removes the padlock in the game. These keys are noted, so that locking the company takes
// back exactly them and leaves the access given on purpose.

type openCompanies struct {
	mu    sync.Mutex
	loads int
	done  map[string]bool // era, company and key that need no further check

	// What the database holds, for every state sent to the browsers.
	all atomic.Pointer[map[openCompany]bool]
}

type openCompany struct {
	ID  int
	Era string
}

func (o *openCompanies) shown(id int, era string) bool {
	all := o.all.Load()
	return all != nil && (*all)[openCompany{id, era}]
}

// loadOpen reads the open companies after a change and tells the browsers.
func (s *server) loadOpen() error {
	rows, err := s.db.db.Query(`SELECT company,era FROM open_companies`)
	if err != nil {
		return err
	}
	defer rows.Close()
	all := map[openCompany]bool{}
	for rows.Next() {
		var c openCompany
		if err := rows.Scan(&c.ID, &c.Era); err != nil {
			return err
		}
		all[c] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.open.all.Store(&all)
	s.game.publish()
	return nil
}

func (s *server) isOpen(id int) (bool, error) {
	era, ok := s.companyEra(id)
	if !ok {
		return false, nil
	}
	n := 0
	err := s.db.db.QueryRow(`SELECT COUNT(*) FROM open_companies WHERE company=? AND era=?`, id, era).Scan(&n)
	return n > 0, err
}

func (s *server) openList() ([]openCompany, error) {
	rows, err := s.db.db.Query(`SELECT company,era FROM open_companies ORDER BY company`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []openCompany{}
	for rows.Next() {
		var c openCompany
		if err := rows.Scan(&c.ID, &c.Era); err != nil {
			return nil, err
		}
		// Companies of other games stay noted, their game may be loaded again.
		if era, ok := s.companyEra(c.ID); ok && era == c.Era {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// syncOpen gives all connected players access to the open companies.
func (s *server) syncOpen(ctx context.Context) error {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	return s.syncOpenLocked(ctx)
}

func (s *server) syncOpenLocked(ctx context.Context) error {
	snap := s.game.snapshot()
	if !snap.Game.Connected || len(snap.Clients) == 0 {
		return nil
	}
	if s.open.done == nil || s.open.loads != snap.Game.Loads {
		s.open.done, s.open.loads = map[string]bool{}, snap.Game.Loads
	}
	list, err := s.openList()
	if err != nil {
		return err
	}
	byRule, err := s.rules.openedByRule()
	if err != nil {
		return err
	}
	var have map[int][]string
	for _, c := range list {
		for _, p := range snap.Clients {
			id := fmt.Sprint(c.Era, " ", c.ID, " ", p.Key)
			if p.Key == "" || s.open.done[id] || s.rules.reserved(c.ID, p.Key, byRule) {
				continue
			}
			if have == nil {
				if have, err = s.companyKeys(ctx); err != nil {
					return err
				}
			}
			if !slices.Contains(have[c.ID], p.Key) {
				// Noted first: a key that is noted but missing does no harm, the opposite would stay forever.
				if _, err := s.db.db.Exec(`INSERT IGNORE INTO open_company_keys (company,era,pubkey) VALUES (?,?,?)`, c.ID, c.Era, p.Key); err != nil {
					return err
				}
				if err := s.changeKey(ctx, c.ID, p.Key, true); err != nil {
					return err
				}
				have[c.ID] = append(have[c.ID], p.Key)
			}
			s.open.done[id] = true
		}
	}
	return nil
}

// watchOpen catches players whose key was not known yet when they joined and other loaded games.
func (s *server) watchOpen(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.syncOpen(ctx); err != nil && ctx.Err() == nil {
				log.Printf("open companies: %v", err)
			}
		}
	}
}

func (s *server) openCompany(ctx context.Context, id int, author string) error {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	era, ok := s.companyEra(id)
	if !ok {
		return errNoCompany
	}
	if _, err := s.db.db.Exec(`INSERT IGNORE INTO open_companies (company,era,author,updated) VALUES (?,?,?,?)`, id, era, author, time.Now().UTC()); err != nil {
		return err
	}
	if err := s.loadOpen(); err != nil {
		return err
	}
	return s.syncOpenLocked(ctx)
}

// lockCompany ends the open state and takes back the access that came from it.
func (s *server) lockCompany(ctx context.Context, id int) error {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	era, ok := s.companyEra(id)
	if !ok {
		return errNoCompany
	}
	rows, err := s.db.db.Query(`SELECT pubkey FROM open_company_keys WHERE company=? AND era=?`, id, era)
	if err != nil {
		return err
	}
	keys := []string{}
	for rows.Next() {
		var k string
		if err = rows.Scan(&k); err != nil {
			break
		}
		keys = append(keys, k)
	}
	rows.Close()
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		have, err := s.companyKeys(ctx)
		if err != nil {
			return err
		}
		for _, k := range keys {
			if !slices.Contains(have[id], k) {
				continue
			}
			if err := s.changeKey(ctx, id, k, false); err != nil {
				return err
			}
		}
	}
	s.open.done = nil
	return s.forgetOpen(id, era)
}

func (s *server) forgetOpen(id int, era string) error {
	if _, err := s.db.db.Exec(`DELETE FROM open_companies WHERE company=? AND era=?`, id, era); err != nil {
		return err
	}
	if _, err := s.db.db.Exec(`DELETE FROM open_company_keys WHERE company=? AND era=?`, id, era); err != nil {
		return err
	}
	return s.loadOpen()
}

// keepAccess makes the access of a player permanent, so that locking the company does not end it.
func (s *server) keepAccess(id int, key string) {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	if era, ok := s.companyEra(id); ok {
		if _, err := s.db.db.Exec(`DELETE FROM open_company_keys WHERE company=? AND era=? AND pubkey=?`, id, era, key); err != nil {
			log.Printf("open companies: %v", err)
		}
	}
}

// temporaryKeys returns the keys that have access only because the company is open.
func (s *server) temporaryKeys(id int) (map[string]bool, error) {
	out := map[string]bool{}
	era, ok := s.companyEra(id)
	if !ok {
		return out, nil
	}
	rows, err := s.db.db.Query(`SELECT pubkey FROM open_company_keys WHERE company=? AND era=?`, id, era)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// removeAccess takes the access of one key to a company. In an open company a connected player
// would get it back at once, so there it only becomes temporary and ends when the company is locked.
func (s *server) removeAccess(ctx context.Context, id int, key string) (temporary bool, err error) {
	s.open.mu.Lock()
	defer s.open.mu.Unlock()
	open, err := s.isOpen(id)
	if err != nil {
		return false, err
	}
	era, _ := s.companyEra(id)
	if open && slices.ContainsFunc(s.game.snapshot().Clients, func(c Client) bool { return c.Key == key }) {
		_, err := s.db.db.Exec(`INSERT IGNORE INTO open_company_keys (company,era,pubkey) VALUES (?,?,?)`, id, era, key)
		return true, err
	}
	if err := s.changeKey(ctx, id, key, false); err != nil {
		return false, err
	}
	s.open.done = nil // the player gets access again when joining an open company
	_, err = s.db.db.Exec(`DELETE FROM open_company_keys WHERE company=? AND era=? AND pubkey=?`, id, era, key)
	return false, err
}

func (s *server) postCompanyOpen(w http.ResponseWriter, r *http.Request, a *Admin) {
	var in struct {
		Company int
		Open    bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	if _, ok := s.companyEra(in.Company); !ok {
		fail(w, http.StatusNotFound, "no_company")
		return
	}
	var err error
	action := "open_company"
	if in.Open {
		err = s.openCompany(r.Context(), in.Company, a.Name)
	} else {
		action = "lock_company"
		err = s.lockCompany(r.Context(), in.Company)
	}
	if err != nil {
		oops(w, err)
		return
	}
	s.rules.touch(in.Company)
	s.log(a, action, "company %d", in.Company)
	time.Sleep(300 * time.Millisecond) // the lists change with the next game commands
	reply(w, map[string]bool{"ok": true})
}
