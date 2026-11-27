package database

import (
	"errors"
	"path/filepath"
	"testing"
)

func testDBPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "chat_test.db")
}

func TestUserAndRoomMessageLifecycle(t *testing.T) {
	path := testDBPath(t)
	db, err := Open(path)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	defer db.Close()

	aliceID, err := CreateUserWithID(db, "alice", "bcrypt-hash-a")
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bobID, err := CreateUserWithID(db, "bob", "bcrypt-hash-b")
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}

	if err := CreateUser(db, "alice", "another-hash"); !errors.Is(err, ErrUserExists) {
		t.Fatalf("duplicate user error = %v, want %v", err, ErrUserExists)
	}

	roomID, err := CreateRoom(db, "general", aliceID)
	if err != nil {
		t.Fatalf("create room: %v", err)
	}
	if err := JoinRoom(db, roomID, bobID); err != nil {
		t.Fatalf("join room: %v", err)
	}
	if err := JoinRoom(db, roomID, bobID); !errors.Is(err, ErrAlreadyMember) {
		t.Fatalf("duplicate membership error = %v, want %v", err, ErrAlreadyMember)
	}

	messageID, err := SaveMessage(db, roomID, bobID, "hello alice")
	if err != nil {
		t.Fatalf("save message: %v", err)
	}
	messages, err := GetMessages(db, roomID, 0, 10)
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(messages))
	}
	if messages[0].ID != messageID || messages[0].Username != "bob" || messages[0].Content != "hello alice" {
		t.Fatalf("unexpected message: %+v", messages[0])
	}
}

func TestSaveMessageRequiresMembership(t *testing.T) {
	path := testDBPath(t)
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	aliceID, err := CreateUserWithID(db, "alice", "hash")
	if err != nil {
		t.Fatal(err)
	}
	bobID, err := CreateUserWithID(db, "bob", "hash")
	if err != nil {
		t.Fatal(err)
	}
	roomID, err := CreateRoom(db, "private", aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveMessage(db, roomID, bobID, "not allowed"); !errors.Is(err, ErrNotMember) {
		t.Fatalf("SaveMessage error = %v, want %v", err, ErrNotMember)
	}
}

func TestCreateRoomDuplicateName(t *testing.T) {
	db, err := Open(testDBPath(t))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	userID, err := CreateUserWithID(db, "alice", "hash")
	if err != nil {
		t.Fatal(err)
	}

	_, err = CreateRoom(db, "general", userID)
	if err != nil {
		t.Fatal(err)
	}

	_, err = CreateRoom(db, "general", userID)
	if !errors.Is(err, ErrRoomExists) {
		t.Fatalf("error = %v, want %v", err, ErrRoomExists)
	}
}
