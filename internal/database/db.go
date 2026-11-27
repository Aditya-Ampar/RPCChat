package database

import (
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite"
)

var (
	ErrUserExists    = errors.New("username already exists")
	ErrUserNotFound  = errors.New("user not found")
	ErrRoomNotFound  = errors.New("room not found")
	ErrAlreadyMember = errors.New("user is already a room member")
	ErrNotMember     = errors.New("user is not a member of this room")
	ErrRoomExists    = errors.New("room already exists")
)

// Open opens the SQLite database and applies all required connection settings
// and schema migrations. A single connection keeps SQLite PRAGMA settings
// consistent across database/sql operations; SQLite still safely serializes
// writes, which is sufficient for this application's initial deployment.
func Open(path string) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("database path cannot be empty")
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite database: %w", err)
	}

	// These settings apply to the single connection used by this DB handle.
	for _, statement := range []string{
		`PRAGMA foreign_keys = ON`,
		`PRAGMA busy_timeout = 5000`,
		`PRAGMA journal_mode = WAL`,
	} {
		if _, err := db.Exec(statement); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("configure sqlite (%s): %w", statement, err)
		}
	}

	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}

	return db, nil
}

// CreateUser inserts a user. The two-user development restriction from the
// original implementation is intentionally removed.
func CreateUser(db *sql.DB, username, passwordHash string) error {
	_, err := CreateUserWithID(db, username, passwordHash)
	return err
}

// CreateUserWithID inserts a user and returns the database-generated ID.
func CreateUserWithID(db *sql.DB, username, passwordHash string) (int64, error) {
	result, err := db.Exec(
		`INSERT INTO users (username, password_hash) VALUES (?, ?)
		 ON CONFLICT(username) DO NOTHING`,
		username,
		passwordHash,
	)
	if err != nil {
		return 0, fmt.Errorf("insert user: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("check inserted user: %w", err)
	}
	if rows == 0 {
		return 0, ErrUserExists
	}

	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("get inserted user ID: %w", err)
	}
	return id, nil
}

// UserCount returns the number of registered users.
func UserCount(db *sql.DB) (int, error) {
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return count, nil
}

// GetUserPasswordHash retrieves the password hash for an existing username.
func GetUserPasswordHash(db *sql.DB, username string) (string, error) {
	var hash string
	err := db.QueryRow(
		`SELECT password_hash FROM users WHERE username = ?`, username,
	).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUserNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get user password hash: %w", err)
	}
	return hash, nil
}

// GetUserByUsername retrieves a user's public database identity.
func GetUserByUsername(db *sql.DB, username string) (User, error) {
	var user User
	err := db.QueryRow(
		`SELECT id, username, created_at FROM users WHERE username = ?`, username,
	).Scan(&user.ID, &user.Username, &user.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user: %w", err)
	}
	return user, nil
}
