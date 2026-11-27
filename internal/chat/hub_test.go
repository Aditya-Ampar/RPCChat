package chat

import (
	"testing"
	"time"

	chatv1 "github.com/Aditya-Ampar/RPCChat/gen/chat/v1"
)

func TestSubscribeAndBroadcast(t *testing.T) {
	hub := NewHub()

	alice := hub.Subscribe(1)
	bob := hub.Subscribe(1)

	message := &chatv1.ChatMessage{
		RoomId:  1,
		Content: "Hello Bob!",
	}

	hub.Broadcast(1, message)

	for name, subscriber := range map[string]*Subscriber{
		"Alice": alice,
		"Bob":   bob,
	} {
		select {
		case received := <-subscriber.Messages:
			if received.Content != message.Content {
				t.Errorf("%s received unexpected message: %s", name, received.Content)
			}
		case <-time.After(time.Second):
			t.Errorf("%s did not receive the message", name)
		}
	}
}

func TestUnsubscribe(t *testing.T) {
	hub := NewHub()

	subscriber := hub.Subscribe(1)
	hub.Unsubscribe(1, subscriber)

	_, ok := <-subscriber.Messages
	if ok {
		t.Fatal("expected subscriber channel to be closed")
	}
}

func TestBroadcastDoesNotCrossRooms(t *testing.T) {
	hub := NewHub()

	room1 := hub.Subscribe(1)
	room2 := hub.Subscribe(2)

	hub.Broadcast(1, &chatv1.ChatMessage{
		RoomId:  1,
		Content: "Room 1 message",
	})

	select {
	case <-room1.Messages:
		// Expected.
	case <-time.After(time.Second):
		t.Fatal("room 1 subscriber did not receive message")
	}

	select {
	case msg := <-room2.Messages:
		t.Fatalf("room 2 received unexpected message: %s", msg.Content)
	default:
		// Expected: no cross-room delivery.
	}
}
