package database

import (
	"database/sql"
	"fmt"
)

var sessionSchema = []string{
	`CREATE TABLE sessions (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        user_id INTEGER NOT NULL,
        token_hash TEXT NOT NULL UNIQUE,
        expires_at INTEGER NOT NULL,
        created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
        revoked_at INTEGER,
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
    )`,
	`CREATE INDEX idx_sessions_user_id ON sessions(user_id)`,
	`CREATE INDEX idx_sessions_expires_at ON sessions(expires_at)`,
}

// migrate applies schema changes in order. Each migration and its version
// record are committed atomically.

func migrate(db *sql.DB) error {
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		)
	`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	var currentVersion int
	if err := db.QueryRow(
		`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`,
	).Scan(&currentVersion); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	if currentVersion < 1 {
		var usersTableExists bool

		err := db.QueryRow(`
			SELECT EXISTS (
				SELECT 1 FROM sqlite_master
				WHERE type = 'table' AND name = 'users'
			)
		`).Scan(&usersTableExists)
		if err != nil {
			return fmt.Errorf("check existing users table: %w", err)
		}

		if usersTableExists {
			// Adopt the old database without destroying existing users.
			if err := adoptLegacySchema(db); err != nil {
				return fmt.Errorf("adopt legacy schema: %w", err)
			}
		} else {
			// Fresh database.
			if err := applyMigration(db, 1, initialSchema); err != nil {
				return err
			}
		}
	}

	// Migration 2: sessions.
	if currentVersion < 2 {
		if err := applyMigration(db, 2, sessionSchema); err != nil {
			return err
		}
	}

	return nil
}

func adoptLegacySchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin legacy migration: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var messagesTableExists bool
	err = tx.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM sqlite_master
			WHERE type = 'table' AND name = 'messages'
		)
	`).Scan(&messagesTableExists)
	if err != nil {
		return fmt.Errorf("check legacy messages table: %w", err)
	}

	if messagesTableExists {
		var legacyTableExists bool

		err = tx.QueryRow(`
			SELECT EXISTS (
				SELECT 1 FROM sqlite_master
				WHERE type = 'table' AND name = 'legacy_messages'
			)
		`).Scan(&legacyTableExists)
		if err != nil {
			return fmt.Errorf("check legacy_messages table: %w", err)
		}

		if legacyTableExists {
			return fmt.Errorf("legacy_messages table already exists")
		}

		if _, err := tx.Exec(
			`ALTER TABLE messages RENAME TO legacy_messages`,
		); err != nil {
			return fmt.Errorf("preserve old messages table: %w", err)
		}
	}

	// initialSchema[0] creates users, which already exists.
	// Execute the remaining statements to create the new chat schema.
	for _, statement := range initialSchema[1:] {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("create new schema: %w", err)
		}
	}

	if _, err := tx.Exec(
		`INSERT INTO schema_migrations (version) VALUES (1)`,
	); err != nil {
		return fmt.Errorf("record legacy migration: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit legacy migration: %w", err)
	}

	return nil
}

func applyMigration(db *sql.DB, version int, statements []string) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin migration %d: %w", version, err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("execute migration %d: %w", version, err)
		}
	}

	if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, version); err != nil {
		return fmt.Errorf("record migration %d: %w", version, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %d: %w", version, err)
	}
	return nil
}

var initialSchema = []string{
	`CREATE TABLE users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		username TEXT NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		CHECK (length(username) BETWEEN 1 AND 32)
	)`,
	`CREATE TABLE rooms (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		created_by INTEGER NOT NULL,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE RESTRICT
	)`,
	`CREATE TABLE room_members (
		room_id INTEGER NOT NULL,
		user_id INTEGER NOT NULL,
		joined_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (room_id, user_id),
		FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE CASCADE,
		FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE messages (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		room_id INTEGER NOT NULL,
		sender_id INTEGER NOT NULL,
		content TEXT NOT NULL,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		CHECK (length(content) > 0),
		FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE CASCADE,
		FOREIGN KEY (sender_id) REFERENCES users(id) ON DELETE RESTRICT
	)`,
	`CREATE INDEX idx_messages_room_id_id ON messages(room_id, id)`,
	`CREATE INDEX idx_room_members_user_id ON room_members(user_id)`,
}

// InitializeSchema is retained temporarily for compatibility with the old
// server entry point. Open already runs migrations, so this is now a no-op
// migration check rather than a second, conflicting schema definition.
func InitializeSchema(db *sql.DB) error {
	return migrate(db)
}
