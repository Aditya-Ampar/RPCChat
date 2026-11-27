package database

import "time"

type User struct {
	ID        int64
	Username  string
	CreatedAt time.Time
}

type Room struct {
	ID        int64
	Name      string
	CreatedBy int64
	CreatedAt time.Time
}

type Message struct {
	ID        int64
	RoomID    int64
	SenderID  int64
	Username  string
	Content   string
	CreatedAt time.Time
}
