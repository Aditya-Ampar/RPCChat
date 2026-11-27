
package database

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrInvalidSession = errors.New("invalid or expired session")

// CreateSession stores a hashed token, never the raw token.
func CreateSession(
	db *sql.DB,
	userID int64,
	tokenHash string,
	expiresAt time.Time,
) error {
	_, err := db.Exec(`
		INSERT INTO sessions (user_id, token_hash, expires_at)
		VALUES (?, ?, ?)
	`, userID, tokenHash, expiresAt.Unix())

	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSessionUser returns the user associated with a valid session.
func GetSessionUser(
	db *sql.DB,
	tokenHash string,
	now time.Time,
) (User, error) {
	var user User

	err := db.QueryRow(`
		SELECT u.id, u.username, u.created_at
		FROM sessions AS s
		JOIN users AS u ON u.id = s.user_id
		WHERE s.token_hash = ?
		  AND s.revoked_at IS NULL
		  AND s.expires_at > ?
	`, tokenHash, now.Unix()).Scan(
		&user.ID,
		&user.Username,
		&user.CreatedAt,
	)

	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrInvalidSession
	}
	if err != nil {
		return User{}, fmt.Errorf("get session user: %w", err)
	}

	return user, nil
}

// RevokeSession invalidates a session. Repeated revocation is harmless.
func RevokeSession(
	db *sql.DB,
	tokenHash string,
	now time.Time,
) error {
	_, err := db.Exec(`
		UPDATE sessions
		SET revoked_at = ?
		WHERE token_hash = ?
		  AND revoked_at IS NULL
	`, now.Unix(), tokenHash)

	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

