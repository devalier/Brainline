// Package store is the permanent log: events are added, never changed.
package store

import (
	"database/sql"
	"encoding/json"
	"strings"

	_ "modernc.org/sqlite"
)

type Event struct {
	Seq  int64           `json:"seq"`
	Line string          `json:"line"`
	TS   int64           `json:"ts"` // milliseconds
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS events(
		seq INTEGER PRIMARY KEY AUTOINCREMENT, line TEXT NOT NULL, ts INTEGER NOT NULL, type TEXT NOT NULL, data TEXT NOT NULL);
		CREATE INDEX IF NOT EXISTS events_line ON events(line, seq)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Append(e *Event) error {
	r, err := s.db.Exec(`INSERT INTO events(line,ts,type,data) VALUES(?,?,?,?)`, e.Line, e.TS, e.Type, string(e.Data))
	if err != nil {
		return err
	}
	e.Seq, err = r.LastInsertId()
	return err
}

// Events returns a line's events in order, or every event when line is empty.
func (s *Store) Events(line string, upTo int64) ([]Event, error) {
	q, args := `SELECT seq,line,ts,type,data FROM events WHERE 1=1`, []any{}
	if line != "" {
		q, args = q+` AND line=?`, append(args, line)
	}
	if upTo > 0 {
		q, args = q+` AND seq<=?`, append(args, upTo)
	}
	return s.query(q+` ORDER BY seq`, args...)
}

// Search finds the newest events containing the text.
func (s *Store) Search(text string, limit int) ([]Event, error) {
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
	return s.query(`SELECT seq,line,ts,type,data FROM events WHERE data LIKE ? ESCAPE '\' AND type<>'run.activity' ORDER BY seq DESC LIMIT ?`, "%"+esc+"%", limit)
}

func (s *Store) query(q string, args ...any) ([]Event, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var d string
		if err := rows.Scan(&e.Seq, &e.Line, &e.TS, &e.Type, &d); err != nil {
			return nil, err
		}
		e.Data = json.RawMessage(d)
		out = append(out, e)
	}
	return out, rows.Err()
}
