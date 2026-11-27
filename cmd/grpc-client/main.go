
package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"strconv"
	"io"


	chatv1 "github.com/Aditya-Ampar/RPCChat/gen/chat/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	serverAddress = "localhost:50051"
	certPath      = "certs/server.crt"
)

func authenticatedContext(accessToken string) context.Context {
	return metadata.AppendToOutgoingContext(
		context.Background(),
		"authorization",
		"Bearer "+accessToken,
	)
}


func runChat(
	client chatv1.ChatServiceClient,
	accessToken string,
	roomID int64,
) error {
	ctx, cancel := context.WithCancel(
		metadata.AppendToOutgoingContext(
			context.Background(),
			"authorization",
			"Bearer "+accessToken,
		),
	)
	defer cancel()

	stream, err := client.Chat(ctx)
	if err != nil {
		return fmt.Errorf("opening chat stream: %w", err)
	}

	// The first frame must subscribe to a room.
	err = stream.Send(&chatv1.ChatClientFrame{
		Payload: &chatv1.ChatClientFrame_Subscribe{
			Subscribe: &chatv1.Subscribe{
				RoomId: roomID,
			},
		},
	})
	if err != nil {
		return fmt.Errorf("subscribing to room: %w", err)
	}

	fmt.Printf("Connected to room %d. Type /exit to leave.\n", roomID)

	// Receive messages independently of terminal input.
	receiverDone := make(chan struct{})

	go func() {
		defer close(receiverDone)

		for {
			frame, err := stream.Recv()
			if err != nil {
				if err != io.EOF && status.Code(err) != codes.Canceled {
					fmt.Printf("\nChat receive error: %v\n", err)
				}
				return
			}

			msg := frame.GetMessage()
			if msg == nil {
				continue
			}

			fmt.Printf(
				"\n[%s] %s: %s\n",
				msg.CreatedAt.AsTime().Format("15:04:05"),
				msg.Username,
				msg.Content,
			)
			fmt.Print("> ")
		}
	}()

	scanner := bufio.NewScanner(os.Stdin)

	for {
		fmt.Print("> ")

		if !scanner.Scan() {
			break
		}

		content := strings.TrimSpace(scanner.Text())

		if content == "/exit" {
			break
		}

		if content == "" {
			continue
		}

		err := stream.Send(&chatv1.ChatClientFrame{
			Payload: &chatv1.ChatClientFrame_SendMessage{
				SendMessage: &chatv1.SendChatMessage{
					Content: content,
				},
			},
		})
		if err != nil {
			cancel()
			<-receiverDone
			return fmt.Errorf("sending message: %w", err)
		}
	}

	// Close the sending side and wait for the receiver to finish.
	err = stream.CloseSend()
	cancel()
	<-receiverDone

	if err != nil {
		return fmt.Errorf("closing chat stream: %w", err)
	}

	return scanner.Err()
}


func main() {
	// Load the server certificate as a trusted certificate.
	certPool, err := credentials.NewClientTLSFromFile(certPath, "localhost")
	if err != nil {
		log.Fatalf("failed to load server certificate: %v", err)
	}

	// Establish the gRPC connection.
	conn, err := grpc.NewClient(
		serverAddress,
		grpc.WithTransportCredentials(certPool),
	)
	if err != nil {
		log.Fatalf("failed to create gRPC connection: %v", err)
	}
	defer conn.Close()

	client := chatv1.NewChatServiceClient(conn)

	fmt.Println("Connected to RPCChat server.")
	fmt.Println("Type 'help' for available commands.")

	scanner := bufio.NewScanner(os.Stdin)

	var accessToken string

	for {
		fmt.Print("\nrpcchat> ")

		if !scanner.Scan() {
			break
		}

		input := strings.TrimSpace(scanner.Text())
		if input == "" {
			continue
		}

		parts := strings.Fields(input)
		command := strings.ToLower(parts[0])

		switch command {
		case "register":
			if len(parts) != 3 {
				fmt.Println("Usage: register <username> <password>")
				continue
			}

			ctx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)

			resp, err := client.Register(ctx, &chatv1.RegisterRequest{
				Username: parts[1],
				Password: parts[2],
			})
			cancel()

			if err != nil {
				fmt.Printf("Registration failed: %v\n", err)
				continue
			}

			fmt.Printf(
				"Account created: %s (ID: %d)\n",
				resp.Username,
				resp.UserId,
			)

		case "login":
			if len(parts) != 3 {
				fmt.Println("Usage: login <username> <password>")
				continue
			}

			ctx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)

			resp, err := client.Login(ctx, &chatv1.LoginRequest{
				Username: parts[1],
				Password: parts[2],
			})
			cancel()

			if err != nil {
				fmt.Printf("Login failed: %v\n", err)
				continue
			}

			accessToken = resp.AccessToken
			fmt.Printf("Logged in as %s.\n", parts[1])

		case "history":
	if len(parts) != 2 {
		fmt.Println("Usage: history <room_id>")
		continue
	}

	if accessToken == "" {
		fmt.Println("You must login first.")
		continue
	}

	roomID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || roomID <= 0 {
		fmt.Println("Invalid room ID.")
		continue
	}

	ctx, cancel := context.WithTimeout(
		authenticatedContext(accessToken),
		5*time.Second,
	)

	resp, err := client.GetHistory(ctx, &chatv1.GetHistoryRequest{
		RoomId: roomID,
		Limit:  50,
	})
	cancel()

	if err != nil {
		fmt.Printf("Failed to retrieve history: %v\n", err)
		continue
	}

	if len(resp.Messages) == 0 {
		fmt.Println("No messages in this room.")
		continue
	}

	for _, msg := range resp.Messages {
		fmt.Printf("[%s] %s: %s\n",
			msg.CreatedAt.AsTime().Format("15:04:05"),
			msg.Username,
			msg.Content,
		)
	}

		case "chat":
	if len(parts) != 2 {
		fmt.Println("Usage: chat <room_id>")
		continue
	}

	if accessToken == "" {
		fmt.Println("You must login first.")
		continue
	}

	roomID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || roomID <= 0 {
		fmt.Println("Invalid room ID.")
		continue
	}

	if err := runChat(client, accessToken, roomID); err != nil {
		fmt.Printf("Chat error: %v\n", err)
	}

		case "help":
			fmt.Println("Commands:")
			fmt.Println("  register <username> <password>")
			fmt.Println("  login <username> <password>")
			fmt.Println("  quit")
			fmt.Println("  create-room <name>")
			fmt.Println("  join-room <room_id>")
			fmt.Println("  history <room_id>")
			fmt.Println("  chat <room_id>")

		case "create-room":
	if len(parts) != 2 {
		fmt.Println("Usage: create-room <name>")
		continue
	}

	if accessToken == "" {
		fmt.Println("You must login first.")
		continue
	}

	ctx, cancel := context.WithTimeout(
		authenticatedContext(accessToken),
		5*time.Second,
	)

	resp, err := client.CreateRoom(ctx, &chatv1.CreateRoomRequest{
		Name: parts[1],
	})
	cancel()

	if err != nil {
		fmt.Printf("Room creation failed: %v\n", err)
		continue
	}

	fmt.Printf("Room created: %s (ID: %d)\n", resp.Name, resp.RoomId)

		case "join-room":
	if len(parts) != 2 {
		fmt.Println("Usage: join-room <room_id>")
		continue
	}

	if accessToken == "" {
		fmt.Println("You must login first.")
		continue
	}

	roomID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || roomID <= 0 {
		fmt.Println("Invalid room ID.")
		continue
	}

	ctx, cancel := context.WithTimeout(
		authenticatedContext(accessToken),
		5*time.Second,
	)

	_, err = client.JoinRoom(ctx, &chatv1.JoinRoomRequest{
		RoomId: roomID,
	})
	cancel()

	if err != nil {
		fmt.Printf("Failed to join room: %v\n", err)
		continue
	}

	fmt.Printf("Joined room %d.\n", roomID)

		case "quit", "exit":
			fmt.Println("Disconnecting...")
			return

		default:
			fmt.Println("Unknown command. Type 'help'.")
		}

		_ = accessToken
	}

	if err := scanner.Err(); err != nil {
		log.Printf("input error: %v", err)
	}
}

