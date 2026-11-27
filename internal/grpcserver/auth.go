package grpcserver

import (
	"context"
	"errors"
	"strings"

	"github.com/Aditya-Ampar/RPCChat/internal/auth"
	"github.com/Aditya-Ampar/RPCChat/internal/database"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type authenticatedUserContextKey struct{}
type authenticatedTokenContextKey struct{}

var authenticatedUserKey = authenticatedUserContextKey{}
var authenticatedTokenKey = authenticatedTokenContextKey{}

// AuthenticatedUser retrieves the authenticated user from the context.
func AuthenticatedUser(ctx context.Context) (database.User, bool) {
	user, ok := ctx.Value(authenticatedUserKey).(database.User)
	return user, ok
}

func AuthenticatedToken(ctx context.Context) (string, bool) {
	token, ok := ctx.Value(authenticatedTokenKey).(string)
	return token, ok
}

// extractToken reads the Authorization metadata.
func extractToken(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", errors.New("missing metadata")
	}

	values := md.Get("authorization")
	if len(values) != 1 {
		return "", errors.New("missing or ambiguous authorization metadata")
	}

	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", errors.New("invalid authorization format")
	}

	return parts[1], nil
}

func validateRequest(
	ctx context.Context,
	authenticator *auth.Authenticator,
) (context.Context, error) {
	token, err := extractToken(ctx)
	if err != nil {
		return nil, status.Error(codes.Unauthenticated, "authentication required")
	}

	user, err := authenticator.Validate(token)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidToken) {
			return nil, status.Error(codes.Unauthenticated, "invalid or expired token")
		}

		return nil, status.Error(codes.Internal, "authentication failed")
	}
	ctx = context.WithValue(ctx, authenticatedUserKey, user)
	ctx = context.WithValue(ctx, authenticatedTokenKey, token)

	return ctx, nil
}

func AuthUnaryInterceptor(
	authenticator *auth.Authenticator,
) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		// Registration and login must be accessible without a token.
		switch info.FullMethod {
		case "/rpcchat.v1.ChatService/Register",
			"/rpcchat.v1.ChatService/Login":
			return handler(ctx, req)
		}

		ctx, err := validateRequest(ctx, authenticator)
		if err != nil {
			return nil, err
		}

		return handler(ctx, req)
	}
}

type authenticatedServerStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *authenticatedServerStream) Context() context.Context {
	return s.ctx
}

func AuthStreamInterceptor(
	authenticator *auth.Authenticator,
) grpc.StreamServerInterceptor {
	return func(
		srv any,
		stream grpc.ServerStream,
		info *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		ctx, err := validateRequest(stream.Context(), authenticator)
		if err != nil {
			return err
		}

		wrapped := &authenticatedServerStream{
			ServerStream: stream,
			ctx:          ctx,
		}

		return handler(srv, wrapped)
	}
}
