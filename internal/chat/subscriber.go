package chat

import chatv1 "github.com/Aditya-Ampar/RPCChat/gen/chat/v1"

type Subscriber struct {
	Messages chan *chatv1.ChatMessage
}

func NewSubscriber(bufferSize int) *Subscriber {
	return &Subscriber{
		Messages: make(chan *chatv1.ChatMessage, bufferSize),
	}
}
