package chat

import "sync"
import "github.com/Aditya-Ampar/RPCChat/gen/chat/v1"

const subscriberBufferSize = 64

type Hub struct {
	mu    sync.RWMutex
	rooms map[int64]map[*Subscriber]struct{}
}

func NewHub() *Hub {
	return &Hub{
		rooms: make(map[int64]map[*Subscriber]struct{}),
	}
}

func (h *Hub) Subscribe(roomID int64) *Subscriber {
	subscriber := NewSubscriber(subscriberBufferSize)

	h.mu.Lock()
	defer h.mu.Unlock()

	if _, exists := h.rooms[roomID]; !exists {
		h.rooms[roomID] = make(map[*Subscriber]struct{})
	}

	h.rooms[roomID][subscriber] = struct{}{}

	return subscriber
}

func (h *Hub) Unsubscribe(roomID int64, subscriber *Subscriber) {
	h.mu.Lock()
	defer h.mu.Unlock()

	subscribers, exists := h.rooms[roomID]
	if !exists {
		return
	}

	if _, exists := subscribers[subscriber]; !exists {
		return
	}

	delete(subscribers, subscriber)
	close(subscriber.Messages)

	if len(subscribers) == 0 {
		delete(h.rooms, roomID)
	}
}

func (h *Hub) Broadcast(roomID int64, message *chatv1.ChatMessage) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	subscribers, exists := h.rooms[roomID]
	if !exists {
		return
	}

	for subscriber := range subscribers {
		select {
		case subscriber.Messages <- message:
		default:
			// Subscriber's buffer is full.
			// Skip delivery rather than blocking other subscribers.
		}
	}
}
