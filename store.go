package main

import (
	"database/sql"
	"errors"
	"sync"
)

type Chat struct {
	JID       string `json:"jid"`
	Name      string `json:"name"`
	Monitored bool   `json:"monitored"`
}

// Store holds user config in the same SQLite file as the whatsmeow session.
type Store struct {
	db *sql.DB
	mu sync.RWMutex
	// in-memory copies so the hot message path never hits disk; refreshed on every write.
	kws       []Keyword
	monitored map[string]string
}

const schema = `
CREATE TABLE IF NOT EXISTS app_keywords(id INTEGER PRIMARY KEY AUTOINCREMENT, word TEXT NOT NULL UNIQUE COLLATE NOCASE, whole_word INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, max_price REAL NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS app_chats(jid TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS app_targets(jid TEXT PRIMARY KEY, label TEXT NOT NULL DEFAULT '');`

func NewStore(db *sql.DB) (*Store, error) {
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	// ponytail: ignore error — fails only when column already exists (older DBs lack it)
	_, _ = db.Exec(`ALTER TABLE app_keywords ADD COLUMN max_price REAL NOT NULL DEFAULT 0`)
	s := &Store{db: db}
	return s, s.reload()
}

func (s *Store) reload() error {
	rows, err := s.db.Query(`SELECT id, word, whole_word, enabled, max_price FROM app_keywords ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var kws []Keyword
	for rows.Next() {
		var k Keyword
		if err := rows.Scan(&k.ID, &k.Word, &k.WholeWord, &k.Enabled, &k.MaxPrice); err != nil {
			return err
		}
		kws = append(kws, k)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	crow, err := s.db.Query(`SELECT jid, name FROM app_chats`)
	if err != nil {
		return err
	}
	defer crow.Close()
	mon := map[string]string{}
	for crow.Next() {
		var j, n string
		if err := crow.Scan(&j, &n); err != nil {
			return err
		}
		mon[j] = n
	}
	s.mu.Lock()
	s.kws, s.monitored = kws, mon
	s.mu.Unlock()
	return crow.Err()
}

func (s *Store) Keywords() []Keyword {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Keyword(nil), s.kws...)
}

func (s *Store) AddKeyword(word string, whole bool, maxPrice float64) error {
	if word == "" {
		return errors.New("palavra vazia")
	}
	if _, err := s.db.Exec(`INSERT INTO app_keywords(word, whole_word, max_price) VALUES(?,?,?)`, word, whole, maxPrice); err != nil {
		return err
	}
	return s.reload()
}

func (s *Store) UpdateKeyword(id int64, enabled, whole bool, maxPrice float64) error {
	if _, err := s.db.Exec(`UPDATE app_keywords SET enabled=?, whole_word=?, max_price=? WHERE id=?`, enabled, whole, maxPrice, id); err != nil {
		return err
	}
	return s.reload()
}

func (s *Store) DeleteKeyword(id int64) error {
	if _, err := s.db.Exec(`DELETE FROM app_keywords WHERE id=?`, id); err != nil {
		return err
	}
	return s.reload()
}

// ChatName returns the stored name and whether the chat is monitored.
func (s *Store) ChatName(jid string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, ok := s.monitored[jid]
	return n, ok
}

func (s *Store) MonitoredSet() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.monitored))
	for k, v := range s.monitored {
		out[k] = v
	}
	return out
}

func (s *Store) SetMonitored(jid, name string, on bool) error {
	if jid == "" {
		return errors.New("jid vazio")
	}
	var err error
	if on {
		_, err = s.db.Exec(`INSERT INTO app_chats(jid,name) VALUES(?,?) ON CONFLICT(jid) DO UPDATE SET name=excluded.name`, jid, name)
	} else {
		_, err = s.db.Exec(`DELETE FROM app_chats WHERE jid=?`, jid)
	}
	if err != nil {
		return err
	}
	return s.reload()
}

type Target struct {
	JID   string `json:"jid"`
	Label string `json:"label"`
}

func (s *Store) Targets() ([]Target, error) {
	rows, err := s.db.Query(`SELECT jid, label FROM app_targets ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Target{}
	for rows.Next() {
		var t Target
		if err := rows.Scan(&t.JID, &t.Label); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) AddTarget(jid, label string) error {
	_, err := s.db.Exec(`INSERT INTO app_targets(jid,label) VALUES(?,?) ON CONFLICT(jid) DO UPDATE SET label=excluded.label`, jid, label)
	return err
}

func (s *Store) DeleteTarget(jid string) error {
	_, err := s.db.Exec(`DELETE FROM app_targets WHERE jid=?`, jid)
	return err
}
