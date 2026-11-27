package grpcserver

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"regexp"

	"github.com/Aditya-Ampar/RPCChat/gen/chat/v1"
	"github.com/Aditya-Ampar/RPCChat/internal/auth"
	"github.com/Aditya-Ampar/RPCChat/internal/chat"
	"github.com/Aditya-Ampar/RPCChat/internal/database"
	"github.com/Aditya-Ampar/RPCChat/internal/ratelimit"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	maxUsernameLength = 32
	minPasswordLength = 8
	maxPasswordLength = 72 // bcrypt's maximum password length in bytes
	maxRoomNameLength = 64
	maxContentBytes   = 64 * 1024

	rateLimitPerSecond = 20.0
	rateLimitBurst     = 30.0

	defaultHistoryLimit = 50
	maxHistoryLimit     = 100
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)

type Server struct {
	chatv1.UnimplementedChatServiceServer

	db            *sql.DB
	authenticator *auth.Authenticator
	limiter       *ratelimit.Limiter
	hub           *chat.Hub
}

func NewServer(db *sql.DB, authenticator *auth.Authenticator) *Server {
	return &Server{
		db:            db,
		authenticator: authenticator,
		limiter: ratelimit.NewLimiter(
			rateLimitBurst,
			rateLimitPerSecond,
		),
		hub: chat.NewHub(),
	}
}

func (s *Server) Register(
	ctx context.Context,
	req *chatv1.RegisterRequest,
) (*chatv1.RegisterResponse, error) {

	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	if len(req.Username) == 0 || len(req.Username) > maxUsernameLength ||
		!usernamePattern.MatchString(req.Username) {
		return nil, status.Error(
			codes.InvalidArgument,
			"username must be 1-32 characters containing only letters, numbers, and underscores",
		)
	}

	if len(req.Password) < minPasswordLength ||
		len(req.Password) > maxPasswordLength {
		return nil, status.Error(
			codes.InvalidArgument,
			"password must be between 8 and 72 bytes",
		)
	}

	passwordHash, err := auth.HashPassword(req.Password)
	if err != nil {
		return nil, status.Error(codes.Internal, "could not process password")
	}

	userID, err := database.CreateUserWithID(
		s.db,
		req.Username,
		passwordHash,
	)

	if errors.Is(err, database.ErrUserExists) {
		return nil, status.Error(codes.AlreadyExists, "username already exists")
	}

	if err != nil {
		return nil, status.Error(codes.Internal, "could not create user")
	}

	return &chatv1.RegisterResponse{
		UserId:   userID,
		Username: req.Username,
	}, nil
}

func (s *Server) Login(
	ctx context.Context,
	req *chatv1.LoginRequest,
) (*chatv1.LoginResponse, error) {

	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	if req.Username == "" || req.Password == "" {
		return nil, status.Error(
			codes.InvalidArgument,
			"username and password are required",
		)
	}

	passwordHash, err := database.GetUserPasswordHash(s.db, req.Username)
	if err != nil {
		// Use the same response for unknown users and wrong passwords.
		// This avoids revealing which usernames exist.
		return nil, status.Error(codes.Unauthenticated, "invalid username or password")
	}

	if err := auth.VerifyPassword(req.Password, passwordHash); err != nil {
		return nil, status.Error(codes.Unauthenticated, "invalid username or password")
	}

	user, err := database.GetUserByUsername(s.db, req.Username)
	if err != nil {
		return nil, status.Error(codes.Internal, "could not retrieve user")
	}

	token, err := s.authenticator.IssueToken(user)
	if err != nil {
		return nil, status.Error(codes.Internal, "could not create session")
	}

	return &chatv1.LoginResponse{
		AccessToken:   token.Value,
		ExpiresAtUnix: token.ExpiresAt.Unix(),
	}, nil
}

func (s *Server) Logout(
	ctx context.Context,
	req *chatv1.LogoutRequest,
) (*chatv1.LogoutResponse, error) {

	token, ok := AuthenticatedToken(ctx)
	if !ok {
		return nil, status.Error(
			codes.Unauthenticated,
			"authentication required",
		)
	}

	if err := s.authenticator.Revoke(token); err != nil {
		return nil, status.Error(
			codes.Internal,
			"could not revoke session",
		)
	}

	return &chatv1.LogoutResponse{}, nil
}

func (s *Server) CreateRoom(
	ctx context.Context,
	req *chatv1.CreateRoomRequest,
) (*chatv1.CreateRoomResponse, error) {

	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	user, ok := AuthenticatedUser(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}

	if len(req.Name) == 0 || len(req.Name) > maxRoomNameLength {
		return nil, status.Error(
			codes.InvalidArgument,
			"room name must be between 1 and 64 bytes",
		)
	}

	roomID, err := database.CreateRoom(s.db, req.Name, user.ID)
	if errors.Is(err, database.ErrRoomExists) {
		return nil, status.Error(codes.AlreadyExists, "room name already exists")
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "could not create room")
	}

	return &chatv1.CreateRoomResponse{
		RoomId: roomID,
		Name:   req.Name,
	}, nil
}

func (s *Server) JoinRoom(
	ctx context.Context,
	req *chatv1.JoinRoomRequest,
) (*chatv1.JoinRoomResponse, error) {

	if req == nil || req.RoomId <= 0 {
		return nil, status.Error(codes.InvalidArgument, "valid room ID is required")
	}

	user, ok := AuthenticatedUser(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}

	err := database.JoinRoom(s.db, req.RoomId, user.ID)

	if errors.Is(err, database.ErrAlreadyMember) {
		return nil, status.Error(codes.AlreadyExists, "already a member of this room")
	}

	if err != nil {
		// Distinguish a nonexistent room from other database failures.
		exists, checkErr := database.RoomExists(s.db, req.RoomId)
		if checkErr != nil {
			return nil, status.Error(codes.Internal, "could not check room")
		}
		if !exists {
			return nil, status.Error(codes.NotFound, "room not found")
		}

		return nil, status.Error(codes.Internal, "could not join room")
	}

	return &chatv1.JoinRoomResponse{}, nil
}

func (s *Server) SendMessage(
	ctx context.Context,
	req *chatv1.SendMessageRequest,
) (*chatv1.SendMessageResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	user, ok := AuthenticatedUser(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}

	if req.RoomId <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid room ID")
	}

	if len(req.Content) == 0 || len(req.Content) > maxContentBytes {
		return nil, status.Error(codes.InvalidArgument, "invalid message content")
	}

	member, err := database.IsRoomMember(s.db, req.RoomId, user.ID)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to verify room membership")
	}
	if !member {
		return nil, status.Error(codes.PermissionDenied, "not a member of this room")
	}

	if !s.limiter.Allow(user.Username) {
		return nil, status.Error(codes.ResourceExhausted, "message rate limit exceeded")
	}

	messageID, err := database.SaveMessage(s.db, req.RoomId, user.ID, req.Content)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to save message")
	}

	// Retrieve the persisted message so the broadcast contains
	// the authoritative database timestamp and message details.
	messages, err := database.GetMessages(s.db, req.RoomId, messageID-1, 1)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to retrieve saved message")
	}

	if len(messages) != 1 {
		return nil, status.Error(codes.Internal, "saved message could not be retrieved")
	}

	message := messages[0]

	s.hub.Broadcast(req.RoomId, &chatv1.ChatMessage{
		Id:        message.ID,
		RoomId:    message.RoomID,
		SenderId:  message.SenderID,
		Username:  message.Username,
		Content:   message.Content,
		CreatedAt: timestamppb.New(message.CreatedAt),
	})

	return &chatv1.SendMessageResponse{
		MessageId: messageID,
	}, nil
}

func (s *Server) GetHistory(
	ctx context.Context,
	req *chatv1.GetHistoryRequest,
) (*chatv1.GetHistoryResponse, error) {

	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	user, ok := AuthenticatedUser(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}

	if req.RoomId <= 0 {
		return nil, status.Error(codes.InvalidArgument, "valid room ID is required")
	}

	if req.AfterMessageId < 0 {
		return nil, status.Error(codes.InvalidArgument, "after_message_id cannot be negative")
	}

	limit := int(req.Limit)

	if limit == 0 {
		limit = defaultHistoryLimit
	}

	if limit < 0 || limit > maxHistoryLimit {
		return nil, status.Error(
			codes.InvalidArgument,
			"history limit must be between 1 and 100",
		)
	}

	member, err := database.IsRoomMember(s.db, req.RoomId, user.ID)
	if err != nil {
		return nil, status.Error(codes.Internal, "could not check room membership")
	}

	if !member {
		return nil, status.Error(
			codes.PermissionDenied,
			"you are not a member of this room",
		)
	}

	messages, err := database.GetMessages(
		s.db,
		req.RoomId,
		req.AfterMessageId,
		limit,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, "could not retrieve message history")
	}

	response := &chatv1.GetHistoryResponse{
		Messages: make([]*chatv1.ChatMessage, 0, len(messages)),
	}

	for _, message := range messages {
		response.Messages = append(response.Messages, &chatv1.ChatMessage{
			Id:        message.ID,
			RoomId:    message.RoomID,
			SenderId:  message.SenderID,
			Username:  message.Username,
			Content:   message.Content,
			CreatedAt: timestamppb.New(message.CreatedAt),
		})
	}

	return response, nil
}

func (s *Server) Chat(
	stream grpc.BidiStreamingServer[
		chatv1.ChatClientFrame,
		chatv1.ChatServerFrame,
	],
) error {
	ctx := stream.Context()

	// 1. Retrieve authenticated user.
	user, ok := AuthenticatedUser(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "authentication required")
	}

	// 2. Receive the initial subscription frame.
	frame, err := stream.Recv()
	if err != nil {
		return err
	}

	subscribe := frame.GetSubscribe()
	if subscribe == nil {
		return status.Error(
			codes.InvalidArgument,
			"first frame must subscribe to a room",
		)
	}

	roomID := subscribe.RoomId
	if roomID <= 0 || subscribe.AfterMessageId < 0 {
		return status.Error(codes.InvalidArgument, "invalid subscription parameters")
	}

	// 3. Verify room membership.
	member, err := database.IsRoomMember(s.db, roomID, user.ID)
	if err != nil {
		return status.Error(codes.Internal, "failed to verify room membership")
	}
	if !member {
		return status.Error(codes.PermissionDenied, "not a member of this room")
	}

	// 4. Subscribe before fetching history to avoid missing new messages.
	subscriber := s.hub.Subscribe(roomID)
	defer s.hub.Unsubscribe(roomID, subscriber)

	// 5. Fetch and deliver message history.
	history, err := database.GetMessages(
		s.db,
		roomID,
		subscribe.AfterMessageId,
		defaultHistoryLimit,
	)
	if err != nil {
		return status.Error(codes.Internal, "failed to retrieve message history")
	}

	lastDeliveredID := subscribe.AfterMessageId

	for _, message := range history {
		response := &chatv1.ChatMessage{
			Id:        message.ID,
			RoomId:    message.RoomID,
			SenderId:  message.SenderID,
			Username:  message.Username,
			Content:   message.Content,
			CreatedAt: timestamppb.New(message.CreatedAt),
		}

		if err := stream.Send(&chatv1.ChatServerFrame{
			Payload: &chatv1.ChatServerFrame_Message{
				Message: response,
			},
		}); err != nil {
			return err
		}

		lastDeliveredID = message.ID
	}

	// 6. Receive client messages concurrently.
	recvErr := make(chan error, 1)

	go func() {
		for {
			frame, err := stream.Recv()
			if err != nil {
				recvErr <- err
				return
			}

			sendMessage := frame.GetSendMessage()
			if sendMessage == nil {
				recvErr <- status.Error(
					codes.InvalidArgument,
					"only send_message frames are allowed after subscription",
				)
				return
			}

			_, err = s.SendMessage(ctx, &chatv1.SendMessageRequest{
				RoomId:  roomID,
				Content: sendMessage.Content,
			})
			if err != nil {
				recvErr <- err
				return
			}
		}
	}()

	// 7. Deliver live messages and handle stream termination.
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()

		case err := <-recvErr:
			if err == io.EOF {
				// Client has finished sending, but can still receive.
				recvErr = nil
				continue
			}
			return err

		case message, ok := <-subscriber.Messages:
			if !ok {
				return nil
			}

			// A message may have appeared in both history and the
			// subscriber channel. Skip anything already delivered.
			if message.Id <= lastDeliveredID {
				continue
			}

			if err := stream.Send(&chatv1.ChatServerFrame{
				Payload: &chatv1.ChatServerFrame_Message{
					Message: message,
				},
			}); err != nil {
				return err
			}

			lastDeliveredID = message.Id
		}
	}
}
