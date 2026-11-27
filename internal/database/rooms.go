package database

import (
	"database/sql"
	"errors"
	"fmt"
)

func CreateRoom(db *sql.DB, name string, creatorID int64) (int64, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, fmt.Errorf("begin create room: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.Exec(
		`INSERT INTO rooms (name, created_by) VALUES (?, ?)
		 ON CONFLICT(name) DO NOTHING`,
		name,
		creatorID,
	)
	if err != nil {
		return 0, fmt.Errorf("insert room: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("check inserted room: %w", err)
	}
	if rows == 0 {
		return 0, ErrRoomExists
	}

	roomID, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("get room ID: %w", err)
	}

	if _, err := tx.Exec(
		`INSERT INTO room_members (room_id, user_id) VALUES (?, ?)`,
		roomID,
		creatorID,
	); err != nil {
		return 0, fmt.Errorf("add room creator as member: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit create room: %w", err)
	}

	return roomID, nil
}

func JoinRoom(db *sql.DB, roomID, userID int64) error {
	result, err := db.Exec(
		`INSERT INTO room_members (room_id, user_id) VALUES (?, ?)
		 ON CONFLICT(room_id, user_id) DO NOTHING`, roomID, userID,
	)
	if err != nil {
		return fmt.Errorf("join room: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("check room membership insert: %w", err)
	}
	if rows == 0 {
		return ErrAlreadyMember
	}
	return nil
}

func SaveMessage(db *sql.DB, roomID, senderID int64, content string) (int64, error) {
	var exists int
	err := db.QueryRow(
		`SELECT 1 FROM room_members WHERE room_id = ? AND user_id = ?`, roomID, senderID,
	).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotMember
	}
	if err != nil {
		return 0, fmt.Errorf("check sender room membership: %w", err)
	}

	result, err := db.Exec(
		`INSERT INTO messages (room_id, sender_id, content) VALUES (?, ?, ?)`,
		roomID, senderID, content,
	)
	if err != nil {
		return 0, fmt.Errorf("save message: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("get message ID: %w", err)
	}
	return id, nil
}

// GetMessages returns messages in ascending ID order, starting strictly after
// afterID. limit must be positive to prevent unbounded history responses.
func GetMessages(db *sql.DB, roomID, afterID int64, limit int) ([]Message, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("message limit must be positive")
	}

	rows, err := db.Query(`
		SELECT m.id, m.room_id, m.sender_id, u.username, m.content, m.created_at
		FROM messages AS m
		JOIN users AS u ON u.id = m.sender_id
		WHERE m.room_id = ? AND m.id > ?
		ORDER BY m.id ASC
		LIMIT ?
	`, roomID, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	defer rows.Close()

	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		if err := rows.Scan(
			&message.ID,
			&message.RoomID,
			&message.SenderID,
			&message.Username,
			&message.Content,
			&message.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	return messages, nil
}

// RoomExists reports whether a room with the given ID exists.
func RoomExists(db *sql.DB, roomID int64) (bool, error) {
	var exists int

	err := db.QueryRow(
		`SELECT 1 FROM rooms WHERE id = ?`,
		roomID,
	).Scan(&exists)

	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check room existence: %w", err)
	}

	return true, nil
}

// IsRoomMember reports whether a user belongs to a room.
func IsRoomMember(db *sql.DB, roomID, userID int64) (bool, error) {
	var exists int

	err := db.QueryRow(
		`SELECT 1 FROM room_members WHERE room_id = ? AND user_id = ?`,
		roomID,
		userID,
	).Scan(&exists)

	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check room membership: %w", err)
	}

	return true, nil
}
