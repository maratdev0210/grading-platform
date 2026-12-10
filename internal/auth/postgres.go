package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrUserNotFound    = errors.New("user not found")
	ErrUserExists      = errors.New("user already exists")
	ErrSessionNotFound = errors.New("session not found")
)

type User struct {
	ID           string
	Username     string
	PasswordHash string `json:"-"`
}

type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (s *PostgresStore) CreateUser(ctx context.Context, username, passwordHash string) (User, error) {
	var user User
	err := s.pool.QueryRow(ctx, `INSERT INTO submissions.users (username, password_hash)
		VALUES ($1, $2) RETURNING id::text, username, password_hash`,
		username, passwordHash).Scan(&user.ID, &user.Username, &user.PasswordHash)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return User{}, ErrUserExists
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

func (s *PostgresStore) FindUser(ctx context.Context, username string) (User, error) {
	var user User
	err := s.pool.QueryRow(ctx, `SELECT id::text, username, password_hash
		FROM submissions.users WHERE username=$1`, username).Scan(
		&user.ID, &user.Username, &user.PasswordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find user: %w", err)
	}
	return user, nil
}

func (s *PostgresStore) SaveSession(ctx context.Context, userID string, digest [32]byte, expiresAt time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO submissions.sessions
		(token_hash, user_id, expires_at) VALUES ($1, $2, $3)`, digest[:], userID, expiresAt)
	if err != nil {
		return fmt.Errorf("save session: %w", err)
	}
	return nil
}

func (s *PostgresStore) UserBySession(ctx context.Context, digest [32]byte) (User, error) {
	var user User
	err := s.pool.QueryRow(ctx, `SELECT u.id::text, u.username, u.password_hash
		FROM submissions.sessions AS s
		JOIN submissions.users AS u ON u.id=s.user_id
		WHERE s.token_hash=$1 AND s.expires_at > now()`, digest[:]).Scan(
		&user.ID, &user.Username, &user.PasswordHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrSessionNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find session: %w", err)
	}
	return user, nil
}

func (s *PostgresStore) DeleteSession(ctx context.Context, digest [32]byte) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM submissions.sessions WHERE token_hash=$1`, digest[:]); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}
