package db

import (
	"context"
	"fmt"
	"time"
)

type State string

var (
	FetchReadyState            State = "READY"
	FetchEnrichingState        State = "ENRICHING"
	FetchReadyForDeliveryState State = "READY_FOR_DELIVERY"
	FetchDeliveringState       State = "DELIVERING"
	FetchProcessedState        State = "PROCESSED"
	FetchFailedState           State = "FAILED"
)

type Fetch struct {
	Id        int64
	CreatedAt time.Time
	State     State
	Receivers string
	Body      *string
	Error     *string
}

const SelectFetchByState = `
SELECT id, created_at, state, body, error FROM fetch_logs
WHERE state = ?
`

func (s *SqliteStorage) GetFetchByState(ctx context.Context, state State) (Fetch, error) {
	row := s.db.QueryRowContext(ctx, SelectFetchByState, state)

	var fetch Fetch
	err := row.Scan(
		&fetch.Id,
		&fetch.CreatedAt,
		&fetch.State,
		&fetch.Body,
		&fetch.Error,
	)
	if err != nil {
		return Fetch{}, fmt.Errorf("Unable to scan fetch for state '%s': %w", state, err)
	}

	return fetch, nil
}

const InsertFetchQuery = `
INSERT INTO fetch_logs DEFAULT VALUES
`

func (s *SqliteStorage) StoreFetch(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, InsertFetchQuery)
	if err != nil {
		return 0, fmt.Errorf("Unable to store fetch: %w", err)
	}

	fetchId, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("Unable to store fetch: %w", err)
	}

	return fetchId, nil
}

const UpdateFetchBodyQuery = `
UPDATE fetch_logs SET body = ? where id = ?
`

func (s *SqliteStorage) StoreBody(ctx context.Context, fetchId int64, body string) error {
	_, err := s.db.ExecContext(ctx, UpdateFetchBodyQuery, body, fetchId)
	if err != nil {
		return fmt.Errorf("Unable to store fetch body: %w", err)
	}
	return nil
}

const UpdateFetchStateQuery = `
UPDATE fetch_logs SET state = ? where id = ?
`

func (s *SqliteStorage) StoreState(ctx context.Context, fetchId int64, state State) error {
	_, err := s.db.ExecContext(ctx, UpdateFetchStateQuery, state, fetchId)
	if err != nil {
		return fmt.Errorf("Unable to store fetch state: %w", err)
	}
	return nil
}

const UpdateFetchErrorQuery = `
UPDATE fetch_logs SET error = ?, state = ? where id = ?
`

func (s *SqliteStorage) StoreError(ctx context.Context, fetchId int64, errorStr string) error {
	_, err := s.db.ExecContext(ctx, UpdateFetchErrorQuery, errorStr, FetchFailedState, fetchId)
	if err != nil {
		return fmt.Errorf("Unable to store fetch error: %w", err)
	}
	return nil
}

const DeleteFetchQuery = `
DELETE FROM fetch_logs WHERE id = ?
`

func (s *SqliteStorage) DeleteFetch(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, DeleteFetchQuery, id)
	if err != nil {
		return fmt.Errorf("Unable to delete fetch: %w", err)
	}

	return nil
}

const DeleteFetchesQuery = `
DELETE FROM fetch_logs WHERE created_at < ?
`

func (s *SqliteStorage) DeleteFetchesOlderThan(ctx context.Context, deadline time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, DeleteFetchesQuery, deadline)
	if err != nil {
		return 0, fmt.Errorf("Unable to delete fetches older than %s: %w", deadline, err)
	}

	rowsDeleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("Unable to get affected rows for fetches: %w", err)
	}

	return rowsDeleted, nil
}
