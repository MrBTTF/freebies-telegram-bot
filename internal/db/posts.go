package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type State string

var (
	PostReadyState            State = "READY"
	PostEnrichingState        State = "ENRICHING"
	PostReadyForDeliveryState State = "READY_FOR_DELIVERY"
	PostDeliveringState       State = "DELIVERING"
	PostProcessedState        State = "PROCESSED"
	PostFailedState           State = "FAILED"
)

type Post struct {
	Id          int64
	FetchId     int64
	Link        string
	Title       string
	Description string
	State       State
	StateReason string
	Attempt     int
	PostedAt    time.Time
	CreatedAt   time.Time
}

const SelectPostsByState = `
SELECT id, fetch_id, link, title, description, state, state_reason, attempt, posted_at, created_at FROM posts
WHERE state = ?
`

func (s *SqliteStorage) GetPostsByState(ctx context.Context, state State) ([]Post, error) {
	rows, err := s.db.QueryContext(ctx, SelectPostsByState, state)
	if err != nil {
		return nil, fmt.Errorf("Unable to scan post for state '%s': %w", state, err)
	}

	var posts []Post
	var stateReason sql.NullString
	for rows.Next() {
		var post Post
		err := rows.Scan(
			&post.Id,
			&post.FetchId,
			&post.Link,
			&post.Title,
			&post.Description,
			&post.State,
			&stateReason,
			&post.Attempt,
			&post.PostedAt,
			&post.CreatedAt,
		)
		if err != nil {
			return []Post{}, fmt.Errorf("Unable to scan post: %w", err)
		}
		post.StateReason = stateReason.String

		posts = append(posts, post)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("Unable to read posts for state '%s': %w", state, err)
	}

	return posts, nil
}

const InsertPostQuery = `
INSERT INTO posts(fetch_id, link, title, description, posted_at) values(?,?,?,?,?)
ON CONFLICT(link) DO NOTHING
`

func (s *SqliteStorage) StorePost(ctx context.Context, fetch_id int64, link, title, description string, postedAt time.Time) error {
	_, err := s.db.ExecContext(ctx, InsertPostQuery, fetch_id, link, title, description, postedAt)
	if err != nil {
		return fmt.Errorf("Unable to store post for fetch id '%d', link '%s': %w", fetch_id, link, err)
	}
	return nil
}

const UpdatePostStateQuery = `
UPDATE posts SET state = ? where id = ?
`

func (s *SqliteStorage) StorePostState(ctx context.Context, postId int64, state State) error {
	_, err := s.db.ExecContext(ctx, UpdatePostStateQuery, state, postId)
	if err != nil {
		return fmt.Errorf("Unable to store post state: %w", err)
	}
	return nil
}

const UpdatePostDescriptionQuery = `
UPDATE posts SET description = ? where id = ?
`

func (s *SqliteStorage) UpdatePostDescription(ctx context.Context, post_id int64, description string) error {
	_, err := s.db.ExecContext(ctx, UpdatePostDescriptionQuery, description, post_id)
	if err != nil {
		return fmt.Errorf("Unable to update post description for post id '%d': %w", post_id, err)
	}
	return nil
}

const UpdatePostAttemptsQuery = `
UPDATE posts
SET 
    attempt = CASE 
        WHEN attempt < ? THEN attempt + 1 
        ELSE attempt 
    END,
    state = CASE 
        WHEN attempt < ? THEN ? 
        ELSE 'FAILED' 
    END,
    state_reason = ?
WHERE id = ?;
`

func (s *SqliteStorage) FailPost(ctx context.Context, post_id int64, newState State, reason string, maxAttempts int) error {
	_, err := s.db.ExecContext(ctx, UpdatePostAttemptsQuery, maxAttempts, maxAttempts, newState, reason, post_id)
	if err != nil {
		return fmt.Errorf("Unable to increase post attempt for post id '%d': %w", post_id, err)
	}
	return nil
}

const SelectPostByLinkQuery = `
SELECT id, fetch_id, link, title, description, state, state_reason, attempt, posted_at, created_at FROM posts
WHERE link = ?
`

func (s *SqliteStorage) GetPostByLink(ctx context.Context, link string) (Post, error) {
	row := s.db.QueryRowContext(ctx, SelectPostByLinkQuery, link)

	var post Post
	err := row.Scan(
		&post.Id,
		&post.FetchId,
		&post.Link,
		&post.Title,
		&post.Description,
		&post.State,
		&post.StateReason,
		&post.Attempt,
		&post.PostedAt,
		&post.CreatedAt,
	)
	if err != nil {
		return Post{}, fmt.Errorf("Unable to scan post for link '%s': %w", link, err)
	}

	return post, nil
}

const SelectPostsByFetchIdQuery = `
SELECT id, fetch_id, link, title, description, state, state_reason, attempt, posted_at, created_at FROM posts
WHERE fetch_id = ?
`

func (s *SqliteStorage) GetPostsByFetchId(ctx context.Context, fetchId int64) ([]Post, error) {
	rows, err := s.db.QueryContext(ctx, SelectPostsByFetchIdQuery, fetchId)
	if err != nil {
		return nil, fmt.Errorf("Unable to read posts: %w", err)
	}
	defer rows.Close()

	var posts []Post
	for rows.Next() {
		var post Post
		err := rows.Scan(
			&post.Id,
			&post.FetchId,
			&post.Link,
			&post.Title,
			&post.Description,
			&post.State,
			&post.StateReason,
			&post.Attempt,
			&post.PostedAt,
			&post.CreatedAt,
		)
		if err != nil {
			return []Post{}, fmt.Errorf("Unable to scan post: %w", err)
		}

		posts = append(posts, post)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("Unable to read posts: %w", err)
	}

	return posts, nil
}

const DeletePostsQuery = `
DELETE FROM posts WHERE created_at < ?
`

func (s *SqliteStorage) DeletePostsOlderThan(ctx context.Context, deadline time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, DeletePostsQuery, deadline)
	if err != nil {
		return 0, fmt.Errorf("Unable to delete posts older than %s: %w", deadline, err)
	}

	rowsDeleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("Unable to get affected rows for posts: %w", err)
	}

	return rowsDeleted, nil
}

type DeliveredPost struct {
	PostId       int64
	Receiver     int64
	DeliveryDate time.Time
}

const InsertDeliveriedPostQuery = `
INSERT INTO delivered_posts(post_id, receiver) values(?,?)
`

func (s *SqliteStorage) StoreDeliveredPost(ctx context.Context, postId, receiver int64) error {
	_, err := s.db.ExecContext(ctx, InsertDeliveriedPostQuery, postId, receiver)
	if err != nil {
		return fmt.Errorf("Unable to store delivered post for post id '%d', receiver '%d': %w", postId, receiver, err)
	}
	return nil
}

const SelectDeliveredPostQuery = `
SELECT post_id, receiver, delivery_date FROM delivered_posts
WHERE post_id = ? AND receiver = ?
`

func (s *SqliteStorage) GetDeliveredPost(ctx context.Context, postId, receiver int64) (DeliveredPost, error) {
	row := s.db.QueryRowContext(ctx, SelectDeliveredPostQuery, postId, receiver)

	var deliveredPost DeliveredPost
	err := row.Scan(
		&deliveredPost.PostId,
		&deliveredPost.Receiver,
		&deliveredPost.DeliveryDate,
	)
	if err != nil {
		return DeliveredPost{}, fmt.Errorf("Unable to scan delivered post for post id '%d': %w", postId, err)
	}

	return deliveredPost, nil
}

const DeleteDeliveredPostsQuery = `
DELETE FROM delivered_posts WHERE delivery_date < ?
`

func (s *SqliteStorage) DeleteDeliveredPostsOlderThan(ctx context.Context, deadline time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, DeleteDeliveredPostsQuery, deadline)
	if err != nil {
		return 0, fmt.Errorf("Unable to delete delivered posts older than %s: %w", deadline, err)
	}

	rowsDeleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("Unable to get affected rows for delivered posts: %w", err)
	}

	return rowsDeleted, nil
}
