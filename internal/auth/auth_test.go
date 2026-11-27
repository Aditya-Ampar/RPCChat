package auth

import (
	"errors"
	"testing"

	"github.com/Aditya-Ampar/RPCChat/internal/database"
)

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("correct-password")
	if err != nil {
		t.Fatal(err)
	}

	if err := VerifyPassword("correct-password", hash); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}

	if err := VerifyPassword("wrong-password", hash); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected invalid credentials, got: %v", err)
	}
}

func TestTokenLifecycle(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	passwordHash, err := HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}

	userID, err := database.CreateUserWithID(db, "testuser", passwordHash)
	if err != nil {
		t.Fatal(err)
	}

	user, err := database.GetUserByUsername(db, "testuser")
	if err != nil {
		t.Fatal(err)
	}
	if user.ID != userID {
		t.Fatal("unexpected user ID")
	}

	authenticator := NewAuthenticator(db)

	token, err := authenticator.IssueToken(user)
	if err != nil {
		t.Fatal(err)
	}

	if token.Value == "" {
		t.Fatal("empty token")
	}

	validated, err := authenticator.Validate(token.Value)
	if err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	if validated.ID != user.ID {
		t.Fatal("token resolved to wrong user")
	}

	if err := authenticator.Revoke(token.Value); err != nil {
		t.Fatal(err)
	}

	_, err = authenticator.Validate(token.Value)
	if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected invalid token after revocation, got: %v", err)
	}
}

func TestTokensAreUnique(t *testing.T) {
	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = database.CreateUserWithID(db, "testuser", "hash")
	if err != nil {
		t.Fatal(err)
	}

	user, err := database.GetUserByUsername(db, "testuser")
	if err != nil {
		t.Fatal(err)
	}

	authenticator := NewAuthenticator(db)

	first, err := authenticator.IssueToken(user)
	if err != nil {
		t.Fatal(err)
	}

	second, err := authenticator.IssueToken(user)
	if err != nil {
		t.Fatal(err)
	}

	if first.Value == second.Value {
		t.Fatal("generated duplicate tokens")
	}
}
