package db

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

type Scanable interface {
	Scan(dest ...any) error
}

type SqliteStorage struct {
	db *sql.DB
}

func NewStorage(db *sql.DB) *SqliteStorage {
	return &SqliteStorage{
		db: db,
	}
}

func (s *SqliteStorage) Vacuum(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `VACUUM`)
	if err != nil {
		return fmt.Errorf("Unable to vacuum db: %w", err)
	}

	return nil
}
