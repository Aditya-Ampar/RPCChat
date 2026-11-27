package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Aditya-Ampar/RPCChat/internal/database"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrInvalidToken       = errors.New("invalid or expired token")
)

const (
	tokenBytes    = 32
	tokenDuration = time.Hour
	bcryptCost    = bcrypt.DefaultCost
)

type Token struct {
	Value     string
	Username  string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

type Authenticator struct {
	db *sql.DB
}

func NewAuthenticator(db *sql.DB) *Authenticator {
	return &Authenticator{
		db: db,
	}
}

// HashPassword hashes a password using bcrypt.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", errors.New("password cannot be empty")
	}

	hash, err := bcrypt.GenerateFromPassword(
		[]byte(password),
		bcryptCost,
	)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}

	return string(hash), nil
}

// VerifyPassword compares a password with its bcrypt hash.
func VerifyPassword(password, hash string) error {
	if err := bcrypt.CompareHashAndPassword(
		[]byte(hash),
		[]byte(password),
	); err != nil {
		return ErrInvalidCredentials
	}

	return nil
}

// IssueToken generates a cryptographically random bearer token.
// Only its SHA-256 hash is persisted.
func (a *Authenticator) IssueToken(user database.User) (*Token, error) {
	if a == nil || a.db == nil {
		return nil, errors.New("authenticator database is not initialized")
	}
	if user.ID <= 0 || user.Username == "" {
		return nil, errors.New("valid user required")
	}

	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("generate token: %w", err)
	}

	value := hex.EncodeToString(raw)
	hash := sha256.Sum256(raw)

	now := time.Now().UTC()
	expiresAt := now.Add(tokenDuration)

	if err := database.CreateSession(
		a.db,
		user.ID,
		hex.EncodeToString(hash[:]),
		expiresAt,
	); err != nil {
		return nil, err
	}

	return &Token{
		Value:     value,
		Username:  user.Username,
		IssuedAt:  now,
		ExpiresAt: expiresAt,
	}, nil
}

// Validate checks whether a token has a valid, unexpired session.
func (a *Authenticator) Validate(tokenValue string) (database.User, error) {
	if a == nil || a.db == nil {
		return database.User{}, errors.New("authenticator database is not initialized")
	}
	if len(tokenValue) != tokenBytes*2 {
		return database.User{}, ErrInvalidToken
	}

	raw, err := hex.DecodeString(tokenValue)
	if err != nil || len(raw) != tokenBytes {
		return database.User{}, ErrInvalidToken
	}

	hash := sha256.Sum256(raw)

	user, err := database.GetSessionUser(
		a.db,
		hex.EncodeToString(hash[:]),
		time.Now().UTC(),
	)
	if err != nil {
		if errors.Is(err, database.ErrInvalidSession) {
			return database.User{}, ErrInvalidToken
		}
		return database.User{}, err
	}

	return user, nil
}

// Revoke invalidates a token persistently.
func (a *Authenticator) Revoke(tokenValue string) error {
	if a == nil || a.db == nil {
		return errors.New("authenticator database is not initialized")
	}
	if len(tokenValue) != tokenBytes*2 {
		return ErrInvalidToken
	}

	raw, err := hex.DecodeString(tokenValue)
	if err != nil || len(raw) != tokenBytes {
		return ErrInvalidToken
	}

	hash := sha256.Sum256(raw)

	return database.RevokeSession(
		a.db,
		hex.EncodeToString(hash[:]),
		time.Now().UTC(),
	)
}
