package grpcserver

import (
	"context"
	"strings"
	"testing"
	"fmt"

	"github.com/Aditya-Ampar/RPCChat/gen/chat/v1"
	"github.com/Aditya-Ampar/RPCChat/internal/auth"
	"github.com/Aditya-Ampar/RPCChat/internal/database"
	"github.com/Aditya-Ampar/RPCChat/internal/ratelimit"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()

	db, err := database.Open(":memory:")
	if err != nil {
		t.Fatalf("open database: %v", err)
	}

	t.Cleanup(func() {
		db.Close()
	})

	authenticator := auth.NewAuthenticator(db)
	return NewServer(db, authenticator)
}

func TestRegister(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	resp, err := s.Register(ctx, &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	if resp.UserId <= 0 {
		t.Fatalf("expected positive user ID, got %d", resp.UserId)
	}

	if resp.Username != "alice" {
		t.Fatalf("username = %q, want alice", resp.Username)
	}
}

func TestRegisterDuplicateUsername(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	req := &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	}

	if _, err := s.Register(ctx, req); err != nil {
		t.Fatalf("first registration: %v", err)
	}

	_, err := s.Register(ctx, req)
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("error code = %v, want AlreadyExists", status.Code(err))
	}
}

func TestRegisterInvalidInput(t *testing.T) {
	s := newTestServer(t)

	tests := []struct {
		name string
		req  *chatv1.RegisterRequest
	}{
		{
			name: "empty username",
			req:  &chatv1.RegisterRequest{Password: "securepassword"},
		},
		{
			name: "invalid username characters",
			req:  &chatv1.RegisterRequest{Username: "alice!", Password: "securepassword"},
		},
		{
			name: "short password",
			req:  &chatv1.RegisterRequest{Username: "alice", Password: "short"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.Register(context.Background(), tt.req)
			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("error code = %v, want InvalidArgument", status.Code(err))
			}
		})
	}
}

func TestLogin(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	_, err := s.Register(ctx, &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	resp, err := s.Login(ctx, &chatv1.LoginRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	if resp.AccessToken == "" {
		t.Fatal("expected a non-empty access token")
	}

	if resp.ExpiresAtUnix <= 0 {
		t.Fatalf("invalid token expiry: %d", resp.ExpiresAtUnix)
	}

	if _, err := s.authenticator.Validate(resp.AccessToken); err != nil {
		t.Fatalf("issued token failed validation: %v", err)
	}
}

func TestLoginInvalidCredentials(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	_, err := s.Register(ctx, &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	tests := []struct {
		name     string
		username string
		password string
	}{
		{"wrong password", "alice", "wrongpassword"},
		{"unknown username", "bob", "securepassword"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.Login(ctx, &chatv1.LoginRequest{
				Username: tt.username,
				Password: tt.password,
			})

			if status.Code(err) != codes.Unauthenticated {
				t.Fatalf("error code = %v, want Unauthenticated", status.Code(err))
			}
		})
	}
}

func TestLogout(t *testing.T) {
	s := newTestServer(t)
	ctx := context.Background()

	_, err := s.Register(ctx, &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	login, err := s.Login(ctx, &chatv1.LoginRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}

	// Simulate the context created by the authentication interceptor.
	logoutCtx := context.WithValue(
		ctx,
		authenticatedTokenKey,
		login.AccessToken,
	)

	_, err = s.Logout(logoutCtx, &chatv1.LogoutRequest{})
	if err != nil {
		t.Fatalf("Logout() error = %v", err)
	}

	// The revoked token must no longer authenticate.
	_, err = s.authenticator.Validate(login.AccessToken)
	if err == nil {
		t.Fatal("expected revoked token to fail validation")
	}
}

func TestCreateRoom(t *testing.T) {
	s := newTestServer(t)

	register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "password123",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: register.UserId, Username: "alice"},
	)

	response, err := s.CreateRoom(ctx, &chatv1.CreateRoomRequest{
		Name: "general",
	})
	if err != nil {
		t.Fatal(err)
	}

	if response.RoomId <= 0 || response.Name != "general" {
		t.Fatalf("unexpected response: %+v", response)
	}

	// The creator should automatically become a room member.
	member, err := database.IsRoomMember(s.db, response.RoomId, register.UserId)
	if err != nil {
		t.Fatal(err)
	}
	if !member {
		t.Fatal("room creator should automatically be a member")
	}
}

func TestCreateRoomDuplicateName(t *testing.T) {
	s := newTestServer(t)

	register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "password123",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: register.UserId, Username: "alice"},
	)

	_, err = s.CreateRoom(ctx, &chatv1.CreateRoomRequest{Name: "general"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.CreateRoom(ctx, &chatv1.CreateRoomRequest{Name: "general"})
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("error code = %v, want AlreadyExists", status.Code(err))
	}
}

func TestJoinRoom(t *testing.T) {
	s := newTestServer(t)

	alice, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "password123",
	})
	if err != nil {
		t.Fatal(err)
	}

	bob, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "bob",
		Password: "password123",
	})
	if err != nil {
		t.Fatal(err)
	}

	aliceCtx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: alice.UserId, Username: "alice"},
	)

	bobCtx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: bob.UserId, Username: "bob"},
	)

	room, err := s.CreateRoom(aliceCtx, &chatv1.CreateRoomRequest{Name: "general"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.JoinRoom(bobCtx, &chatv1.JoinRoomRequest{RoomId: room.RoomId})
	if err != nil {
		t.Fatal(err)
	}

	member, err := database.IsRoomMember(s.db, room.RoomId, bob.UserId)
	if err != nil {
		t.Fatal(err)
	}
	if !member {
		t.Fatal("bob should be a member after joining")
	}

	// Joining twice should fail.
	_, err = s.JoinRoom(bobCtx, &chatv1.JoinRoomRequest{RoomId: room.RoomId})
	if status.Code(err) != codes.AlreadyExists {
		t.Fatalf("error code = %v, want AlreadyExists", status.Code(err))
	}
}

func TestJoinNonexistentRoom(t *testing.T) {
	s := newTestServer(t)

	register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "password123",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: register.UserId, Username: "alice"},
	)

	_, err = s.JoinRoom(ctx, &chatv1.JoinRoomRequest{RoomId: 9999})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("error code = %v, want NotFound", status.Code(err))
	}
}

func TestSendMessage(t *testing.T) {
	s := newTestServer(t)

	register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: register.UserId, Username: "alice"},
	)

	room, err := s.CreateRoom(ctx, &chatv1.CreateRoomRequest{
		Name: "general",
	})
	if err != nil {
		t.Fatal(err)
	}

	response, err := s.SendMessage(ctx, &chatv1.SendMessageRequest{
		RoomId:  room.RoomId,
		Content: "Hello, everyone!",
	})
	if err != nil {
		t.Fatalf("SendMessage() error = %v", err)
	}

	if response.MessageId <= 0 {
		t.Fatalf("expected positive message ID, got %d", response.MessageId)
	}

	messages, err := database.GetMessages(s.db, room.RoomId, 0, 10)
	if err != nil {
		t.Fatal(err)
	}

	if len(messages) != 1 {
		t.Fatalf("got %d messages, want 1", len(messages))
	}

	if messages[0].Content != "Hello, everyone!" {
		t.Fatalf("message content = %q, unexpected", messages[0].Content)
	}
}

func TestSendMessageNonMember(t *testing.T) {
	s := newTestServer(t)

	alice, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatal(err)
	}

	bob, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "bob",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatal(err)
	}

	aliceCtx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: alice.UserId, Username: "alice"},
	)

	bobCtx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: bob.UserId, Username: "bob"},
	)

	room, err := s.CreateRoom(aliceCtx, &chatv1.CreateRoomRequest{
		Name: "private",
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.SendMessage(bobCtx, &chatv1.SendMessageRequest{
		RoomId:  room.RoomId,
		Content: "I shouldn't be able to send this",
	})

	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("error code = %v, want PermissionDenied", status.Code(err))
	}
}

func TestSendMessageInvalidContent(t *testing.T) {
	s := newTestServer(t)

	register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: register.UserId, Username: "alice"},
	)

	room, err := s.CreateRoom(ctx, &chatv1.CreateRoomRequest{Name: "general"})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		content string
	}{
		{name: "empty message", content: ""},
		{name: "oversized message", content: strings.Repeat("a", maxContentBytes+1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.SendMessage(ctx, &chatv1.SendMessageRequest{
				RoomId:  room.RoomId,
				Content: tt.content,
			})

			if status.Code(err) != codes.InvalidArgument {
				t.Fatalf("error code = %v, want InvalidArgument", status.Code(err))
			}
		})
	}
}

func TestSendMessageRateLimit(t *testing.T) {
	s := newTestServer(t)

	// Allow one message, with no token refill.
	s.limiter = ratelimit.NewLimiter(1, 0)

	register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
		Username: "alice",
		Password: "securepassword",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.WithValue(
		context.Background(),
		authenticatedUserKey,
		database.User{ID: register.UserId, Username: "alice"},
	)

	room, err := s.CreateRoom(ctx, &chatv1.CreateRoomRequest{Name: "general"})
	if err != nil {
		t.Fatal(err)
	}

	req := &chatv1.SendMessageRequest{
		RoomId:  room.RoomId,
		Content: "Hello!",
	}

	// First message should succeed.
	if _, err := s.SendMessage(ctx, req); err != nil {
		t.Fatalf("first SendMessage() error = %v", err)
	}

	// Second message should be rate limited.
	_, err = s.SendMessage(ctx, req)
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("error code = %v, want ResourceExhausted", status.Code(err))
	}
}

func TestGetHistoryPagination(t *testing.T) {
    s := newTestServer(t)

    register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
        Username: "alice",
        Password: "password123",
    })
    if err != nil {
        t.Fatal(err)
    }

    ctx := context.WithValue(context.Background(), authenticatedUserKey,
        database.User{ID: register.UserId, Username: "alice"})

    room, err := s.CreateRoom(ctx, &chatv1.CreateRoomRequest{Name: "general"})
    if err != nil {
        t.Fatal(err)
    }

    for i := 1; i <= 5; i++ {
        _, err := s.SendMessage(ctx, &chatv1.SendMessageRequest{
            RoomId: room.RoomId,
            Content: fmt.Sprintf("message %d", i),
        })
        if err != nil {
            t.Fatal(err)
        }
    }

    first, err := s.GetHistory(ctx, &chatv1.GetHistoryRequest{
        RoomId: room.RoomId,
        Limit:  2,
    })
    if err != nil {
        t.Fatal(err)
    }

    if len(first.Messages) != 2 {
        t.Fatalf("expected 2 messages, got %d", len(first.Messages))
    }

    second, err := s.GetHistory(ctx, &chatv1.GetHistoryRequest{
        RoomId:         room.RoomId,
        AfterMessageId: first.Messages[1].Id,
        Limit:          2,
    })
    if err != nil {
        t.Fatal(err)
    }

    if len(second.Messages) != 2 {
        t.Fatalf("expected 2 messages, got %d", len(second.Messages))
    }

    if second.Messages[0].Content != "message 3" {
        t.Errorf("expected message 3, got %q", second.Messages[0].Content)
    }
}

func TestGetHistoryNonMember(t *testing.T) {
    s := newTestServer(t)

    alice, err := s.Register(context.Background(), &chatv1.RegisterRequest{
        Username: "alice",
        Password: "password123",
    })
    if err != nil {
        t.Fatal(err)
    }

    bob, err := s.Register(context.Background(), &chatv1.RegisterRequest{
        Username: "bob",
        Password: "password123",
    })
    if err != nil {
        t.Fatal(err)
    }

    aliceCtx := context.WithValue(context.Background(), authenticatedUserKey,
        database.User{ID: alice.UserId, Username: "alice"})

    bobCtx := context.WithValue(context.Background(), authenticatedUserKey,
        database.User{ID: bob.UserId, Username: "bob"})

    room, err := s.CreateRoom(aliceCtx, &chatv1.CreateRoomRequest{Name: "private"})
    if err != nil {
        t.Fatal(err)
    }

    _, err = s.GetHistory(bobCtx, &chatv1.GetHistoryRequest{
        RoomId: room.RoomId,
    })

    if status.Code(err) != codes.PermissionDenied {
        t.Fatalf("expected PermissionDenied, got %v", err)
    }
}

func TestGetHistoryInvalidLimit(t *testing.T) {
    s := newTestServer(t)

    register, err := s.Register(context.Background(), &chatv1.RegisterRequest{
        Username: "alice",
        Password: "password123",
    })
    if err != nil {
        t.Fatal(err)
    }

    ctx := context.WithValue(context.Background(), authenticatedUserKey,
        database.User{ID: register.UserId, Username: "alice"})

    room, err := s.CreateRoom(ctx, &chatv1.CreateRoomRequest{Name: "general"})
    if err != nil {
        t.Fatal(err)
    }

    limits := []int32{-1, 101}

    for _, limit := range limits {
        _, err := s.GetHistory(ctx, &chatv1.GetHistoryRequest{
            RoomId: room.RoomId,
            Limit:  limit,
        })

        if status.Code(err) != codes.InvalidArgument {
            t.Errorf("limit %d: expected InvalidArgument, got %v", limit, err)
        }
    }
	}
