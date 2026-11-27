package main

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	chatv1 "github.com/Aditya-Ampar/RPCChat/gen/chat/v1"
	"github.com/Aditya-Ampar/RPCChat/internal/auth"
	"github.com/Aditya-Ampar/RPCChat/internal/database"
	"github.com/Aditya-Ampar/RPCChat/internal/grpcserver"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const (
	listenAddress = ":50051"
	databasePath  = "chat.db"
	certPath      = "certs/server.crt"
	keyPath       = "certs/server.key"
)

func main() {
	// 1. Handle shutdown signals.
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	// 2. Open the database.
	db, err := database.Open(databasePath)
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer db.Close()

	// 3. Initialize authentication.
	authenticator := auth.NewAuthenticator(db)

	// 4. Create the gRPC application service.
	chatService := grpcserver.NewServer(db, authenticator)

	// 5. Load the TLS certificate.
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		log.Fatalf("failed to load TLS certificate: %v", err)
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}

	// 6. Configure gRPC with TLS and authentication interceptors.
	server := grpc.NewServer(
		grpc.Creds(credentials.NewTLS(tlsConfig)),
		grpc.ChainUnaryInterceptor(
			grpcserver.AuthUnaryInterceptor(authenticator),
		),
		grpc.ChainStreamInterceptor(
			grpcserver.AuthStreamInterceptor(authenticator),
		),
	)

	// 7. Register the generated protobuf service.
	chatv1.RegisterChatServiceServer(server, chatService)

	// 8. Create the TCP listener.
	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		log.Fatalf("failed to listen on %s: %v", listenAddress, err)
	}

	log.Printf("RPCChat gRPC server listening on %s", listenAddress)
	log.Println("TLS enabled")

	// 9. Start serving.
	serveErr := make(chan error, 1)

	go func() {
		serveErr <- server.Serve(listener)
	}()

	// 10. Wait for shutdown or a server error.
	select {
	case <-ctx.Done():
		log.Println("shutdown signal received")
		server.GracefulStop()
		log.Println("gRPC server stopped")

	case err := <-serveErr:
		if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			log.Fatalf("gRPC server failed: %v", err)
		}
	}
}
