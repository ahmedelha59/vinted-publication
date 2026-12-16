package main

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"os"
	"strings"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Article = une ligne (colonne -> valeur).
type Article map[string]string

type Source interface {
	Fetch(ctx context.Context) ([]Article, error)
	// MarkPublished est appelé après succès (no-op si non supporté).
	MarkPublished(ctx context.Context, id, remoteID string) error
	Close() error
}

func NewSource(c SourceConfig) (Source, error) {
	switch c.Type {
	case "csv":
		return &csvSource{cfg: c}, nil
	case "sql":
		db, err := sql.Open(c.Driver, c.DSN)
		if err != nil {
			return nil, err
		}
		return &sqlSource{cfg: c, db: db}, nil
	}
	return nil, fmt.Errorf("source inconnue %q", c.Type)
}

// ---------- CSV ----------

type csvSource struct{ cfg SourceConfig }

func (s *csvSource) Fetch(context.Context) ([]Article, error) {
	f, err := os.Open(s.cfg.Path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.Comma = []rune(s.cfg.Delimiter)[0]
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("lecture csv: %w", err)
	}
	if len(rows) < 1 {
		return nil, nil
	}
	header := rows[0]
	for i := range header {
		header[i] = strings.TrimSpace(strings.TrimPrefix(header[i], "\ufeff"))
	}
	var out []Article
	for _, row := range rows[1:] {
		a := Article{}
		for i, h := range header {
			if i < len(row) {
				a[h] = row[i]
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func (s *csvSource) MarkPublished(context.Context, string, string) error { return nil }
func (s *csvSource) Close() error                                        { return nil }

// ---------- SQL ----------

type sqlSource struct {
	cfg SourceConfig
	db  *sql.DB
}

func (s *sqlSource) Fetch(ctx context.Context) ([]Article, error) {
	rows, err := s.db.QueryContext(ctx, s.cfg.Query)
	if err != nil {
		return nil, fmt.Errorf("requête sql: %w", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []Article
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		a := Article{}
		for i, c := range cols {
			a[c] = vals[i].String
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *sqlSource) MarkPublished(ctx context.Context, id, remoteID string) error {
	if s.cfg.MarkPublished == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, s.cfg.MarkPublished, id, remoteID)
	return err
}

func (s *sqlSource) Close() error { return s.db.Close() }
