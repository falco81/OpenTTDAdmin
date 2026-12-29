package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/go-sql-driver/mysql"
)

// ChatMessage is one line of the chat history.
type ChatMessage struct {
	ID      int64     `json:"id"`
	Time    time.Time `json:"time"`
	Kind    string    `json:"kind"`
	Author  string    `json:"author"`
	Company int       `json:"company"`
	Text    string    `json:"text"`

	client uint32 // the player who wrote it, only known while it is new
	visit  int64
}

// AuditEntry records one administrative action.
type AuditEntry struct {
	ID     int64     `json:"id"`
	Time   time.Time `json:"time"`
	Admin  string    `json:"admin"`
	Action string    `json:"action"`
	Detail string    `json:"detail"`
}

// Admin is a web administrator.
type Admin struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Lang      string     `json:"lang"`
	Created   time.Time  `json:"created"`
	LastLogin *time.Time `json:"lastLogin"`
}

type store struct{ db *sql.DB }

// migrations are applied in order and must never be edited once released.
var migrations = [][]string{
	{
		`CREATE TABLE admins (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			name VARCHAR(64) NOT NULL UNIQUE,
			password VARCHAR(255) NOT NULL,
			lang CHAR(2) NOT NULL DEFAULT 'en',
			created DATETIME NOT NULL,
			last_login DATETIME NULL)`,
		`CREATE TABLE sessions (
			token BINARY(32) PRIMARY KEY,
			admin_id BIGINT NOT NULL,
			expires DATETIME NOT NULL,
			KEY (expires),
			FOREIGN KEY (admin_id) REFERENCES admins(id) ON DELETE CASCADE)`,
		`CREATE TABLE chat (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			time DATETIME(3) NOT NULL,
			kind VARCHAR(16) NOT NULL,
			author VARCHAR(255) NOT NULL,
			company TINYINT UNSIGNED NOT NULL DEFAULT 0,
			text TEXT NOT NULL,
			KEY (time))`,
		`CREATE TABLE audit (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			time DATETIME(3) NOT NULL,
			admin VARCHAR(64) NOT NULL,
			action VARCHAR(64) NOT NULL,
			detail TEXT NOT NULL,
			KEY (time))`,
		`CREATE TABLE game_settings (
			name VARCHAR(128) PRIMARY KEY,
			value TEXT NOT NULL,
			admin VARCHAR(64) NOT NULL,
			updated DATETIME NOT NULL)`,
		`CREATE TABLE company_stats (
			time DATETIME NOT NULL,
			company TINYINT UNSIGNED NOT NULL,
			money BIGINT NOT NULL,
			value BIGINT NOT NULL,
			income BIGINT NOT NULL,
			vehicles INT NOT NULL,
			PRIMARY KEY (time, company))`,
	},
	{
		`CREATE TABLE players (
			pubkey CHAR(64) PRIMARY KEY,
			name VARCHAR(255) NOT NULL,
			seen DATETIME NOT NULL)`,
		`CREATE TABLE company_passwords (
			company TINYINT UNSIGNED NOT NULL,
			era VARCHAR(32) NOT NULL,
			password VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
			author VARCHAR(255) NOT NULL,
			updated DATETIME NOT NULL,
			PRIMARY KEY (company, era))`,
	},
	{
		`CREATE TABLE options (
			name VARCHAR(64) PRIMARY KEY,
			value TEXT NOT NULL)`,
	},
	{
		`CREATE TABLE open_companies (
			company TINYINT UNSIGNED NOT NULL,
			era VARCHAR(32) NOT NULL,
			author VARCHAR(255) NOT NULL,
			updated DATETIME NOT NULL,
			PRIMARY KEY (company, era))`,
		`CREATE TABLE open_company_keys (
			company TINYINT UNSIGNED NOT NULL,
			era VARCHAR(32) NOT NULL,
			pubkey CHAR(64) NOT NULL,
			PRIMARY KEY (company, era, pubkey))`,
	},
	{
		`CREATE TABLE status_history (
			time DATETIME PRIMARY KEY,
			speed FLOAT NULL,
			speed_min FLOAT NULL,
			tick FLOAT NULL,
			tick_max FLOAT NULL,
			t_station FLOAT NULL,
			t_train FLOAT NULL,
			t_road FLOAT NULL,
			t_ship FLOAT NULL,
			t_aircraft FLOAT NULL,
			t_land FLOAT NULL,
			t_link FLOAT NULL,
			t_script FLOAT NULL,
			players FLOAT NULL,
			vehicles FLOAT NULL,
			game_cpu FLOAT NULL,
			game_mem DOUBLE NULL,
			cpu FLOAT NULL,
			cpu_max FLOAT NULL,
			cpu_wait FLOAT NULL,
			cpu_steal FLOAT NULL,
			load1 FLOAT NULL,
			mem DOUBLE NULL,
			swap DOUBLE NULL,
			disk DOUBLE NULL,
			disk_read FLOAT NULL,
			disk_write FLOAT NULL,
			net_in FLOAT NULL,
			net_out FLOAT NULL,
			app_cpu FLOAT NULL,
			app_mem DOUBLE NULL,
			db_cpu FLOAT NULL,
			db_mem DOUBLE NULL)`,
	},
	{
		`CREATE TABLE backup_targets (
			id CHAR(12) PRIMARY KEY,
			created DATETIME(6) NOT NULL,
			data MEDIUMTEXT NOT NULL,
			last TEXT NULL)`,
		`CREATE TABLE backup_log (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			time DATETIME NOT NULL,
			kind VARCHAR(8) NOT NULL,
			data MEDIUMTEXT NOT NULL,
			KEY (kind, id))`,
	},
	{
		`CREATE TABLE message_templates (
			id CHAR(12) PRIMARY KEY,
			created DATETIME(6) NOT NULL,
			data MEDIUMTEXT NOT NULL)`,
		`CREATE TABLE message_rules (
			id CHAR(12) PRIMARY KEY,
			created DATETIME(6) NOT NULL,
			data MEDIUMTEXT NOT NULL)`,
		`CREATE TABLE message_log (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			time DATETIME NOT NULL,
			data TEXT NOT NULL)`,
	},
	{
		`CREATE TABLE company_life (
			company TINYINT UNSIGNED NOT NULL,
			era VARCHAR(32) NOT NULL,
			idle BIGINT NOT NULL,
			protected BOOLEAN NOT NULL,
			PRIMARY KEY (company, era))`,
		`CREATE TABLE rule_bonus (
			seed BIGINT NOT NULL,
			pubkey CHAR(64) NOT NULL,
			PRIMARY KEY (seed, pubkey))`,
	},
	{
		`CREATE TABLE visits (
			id BIGINT AUTO_INCREMENT PRIMARY KEY,
			client INT UNSIGNED NOT NULL,
			pubkey CHAR(64) NOT NULL,
			name VARCHAR(255) NOT NULL,
			ip VARCHAR(64) NOT NULL,
			web BOOLEAN NOT NULL,
			started DATETIME(3) NOT NULL,
			seen DATETIME(3) NOT NULL,
			ended DATETIME(3) NULL,
			reason VARCHAR(16) NOT NULL,
			KEY (pubkey, id),
			KEY (ip),
			KEY (ended))`,
		`ALTER TABLE chat ADD COLUMN visit BIGINT NOT NULL DEFAULT 0, ADD KEY (visit)`,
		`ALTER TABLE players ADD COLUMN role VARCHAR(16) NOT NULL DEFAULT '', ADD COLUMN note TEXT NOT NULL DEFAULT ''`,
	},
	{
		`ALTER TABLE players ADD COLUMN powers VARCHAR(255) NOT NULL DEFAULT ''`,
	},
}

// dataSource describes the connection. With parse, times are read as times and not as texts.
func dataSource(c DBConfig, parse bool) string {
	m := mysql.NewConfig()
	m.User, m.Passwd, m.DBName = c.User, c.Password, c.Name
	m.Net, m.Addr = "tcp", c.Address
	if len(c.Address) > 0 && c.Address[0] == '/' {
		m.Net = "unix"
	}
	m.ParseTime, m.Loc = parse, time.UTC
	m.Params = map[string]string{"time_zone": "'+00:00'"}
	m.Collation = "utf8mb4_unicode_ci"
	m.Timeout = 5 * time.Second
	return m.FormatDSN()
}

func openStore(ctx context.Context, c DBConfig) (*store, error) {
	db, err := sql.Open("mysql", dataSource(c, true))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetConnMaxLifetime(3 * time.Minute)
	for i := 0; ; i++ {
		if err = db.PingContext(ctx); err == nil {
			break
		}
		if i == 15 || ctx.Err() != nil {
			return nil, fmt.Errorf("cannot reach the database: %w", err)
		}
		time.Sleep(2 * time.Second)
	}
	s := &store{db}
	return s, s.migrate(ctx)
}

func (s *store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INT NOT NULL)`); err != nil {
		return err
	}
	have := 0
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&have); err != nil {
		return err
	}
	if have > len(migrations) {
		return fmt.Errorf("the database schema (%d) is newer than this version of OpenTTDAdmin", have)
	}
	for v := have; v < len(migrations); v++ {
		for _, q := range migrations[v] {
			if _, err := s.db.ExecContext(ctx, q); err != nil {
				return fmt.Errorf("database migration %d: %w", v+1, err)
			}
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version VALUES (?)`, v+1); err != nil {
			return err
		}
	}
	return nil
}

// option returns a setting of OpenTTDAdmin itself, empty when it was never changed.
func (s *store) option(name string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM options WHERE name=?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func (s *store) setOption(name, value string) error {
	_, err := s.db.Exec(`REPLACE INTO options VALUES (?,?)`, name, value)
	return err
}

func (s *store) addChat(m *ChatMessage) error {
	m.Time = time.Now().UTC()
	r, err := s.db.Exec(`INSERT INTO chat (time,kind,author,company,text,visit) VALUES (?,?,?,?,?,?)`, m.Time, m.Kind, m.Author, m.Company, m.Text, m.visit)
	if err == nil {
		m.ID, _ = r.LastInsertId()
	}
	return err
}

func (s *store) chat(before int64, limit int) ([]ChatMessage, error) {
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := s.db.Query(`SELECT id,time,kind,author,company,text FROM chat WHERE id<? ORDER BY id DESC LIMIT ?`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatMessage{}
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.Time, &m.Kind, &m.Author, &m.Company, &m.Text); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *store) addAudit(admin, action, detail string) error {
	_, err := s.db.Exec(`INSERT INTO audit (time,admin,action,detail) VALUES (?,?,?,?)`, time.Now().UTC(), admin, action, detail)
	return err
}

func (s *store) audit(limit int) ([]AuditEntry, error) {
	return auditRows(s.db.Query(`SELECT id,time,admin,action,detail FROM audit ORDER BY id DESC LIMIT ?`, limit))
}

func (s *store) auditOf(admin string, limit int) ([]AuditEntry, error) {
	return auditRows(s.db.Query(`SELECT id,time,admin,action,detail FROM audit WHERE admin=? ORDER BY id DESC LIMIT ?`, admin, limit))
}

func auditRows(rows *sql.Rows, err error) ([]AuditEntry, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var a AuditEntry
		if err := rows.Scan(&a.ID, &a.Time, &a.Admin, &a.Action, &a.Detail); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *store) admins() ([]Admin, error) {
	rows, err := s.db.Query(`SELECT id,name,lang,created,last_login FROM admins ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Admin{}
	for rows.Next() {
		var a Admin
		if err := rows.Scan(&a.ID, &a.Name, &a.Lang, &a.Created, &a.LastLogin); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *store) managed() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT name,value FROM game_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *store) setManaged(name, value, admin string) error {
	_, err := s.db.Exec(`INSERT INTO game_settings (name,value,admin,updated) VALUES (?,?,?,?)
		ON DUPLICATE KEY UPDATE value=VALUES(value),admin=VALUES(admin),updated=VALUES(updated)`, name, value, admin, time.Now().UTC())
	return err
}

func (s *store) sample(cs []Company) error {
	now := time.Now().UTC().Truncate(time.Minute)
	for _, c := range cs {
		n := 0
		for _, v := range c.Vehicles {
			n += int(v)
		}
		if _, err := s.db.Exec(`REPLACE INTO company_stats VALUES (?,?,?,?,?,?)`, now, c.ID, c.Money, c.Value, c.Income, n); err != nil {
			return err
		}
	}
	return nil
}

// StatPoint is one historical sample of a company.
type StatPoint struct {
	Time     int64 `json:"t"`
	Company  int   `json:"c"`
	Money    int64 `json:"money"`
	Value    int64 `json:"value"`
	Vehicles int   `json:"vehicles"`
}

func (s *store) history(hours int) ([]StatPoint, error) {
	// Thin long ranges out to at most about 300 samples per company.
	step := hours * 3600 / 300
	if step < 300 {
		step = 300
	}
	rows, err := s.db.Query(`SELECT MIN(UNIX_TIMESTAMP(time)),company,CAST(AVG(money) AS SIGNED),CAST(AVG(value) AS SIGNED),CAST(AVG(vehicles) AS SIGNED)
		FROM company_stats WHERE time>? GROUP BY company, UNIX_TIMESTAMP(time) DIV ? ORDER BY 1`, time.Now().UTC().Add(-time.Duration(hours)*time.Hour), step)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatPoint{}
	for rows.Next() {
		var p StatPoint
		if err := rows.Scan(&p.Time, &p.Company, &p.Money, &p.Value, &p.Vehicles); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *store) cleanup() {
	now := time.Now().UTC()
	s.db.Exec(`DELETE FROM sessions WHERE expires<?`, now)
	s.db.Exec(`DELETE FROM status_history WHERE time<?`, now.AddDate(0, 0, -90))
	s.db.Exec(`DELETE FROM company_stats WHERE time<?`, now.AddDate(0, 0, -90))
	if err := s.forgetOld(); err != nil {
		log.Printf("history: %v", err)
	}
	s.db.Exec(`DELETE FROM audit WHERE time<?`, now.AddDate(-1, 0, 0))
}
