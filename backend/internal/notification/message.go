// Package notification defines and renders transactional messages.
package notification

import "context"

type Message struct {
	To      string
	Subject string
	Text    string
	// HTML — вёрстка письма; пусто = только text/plain. Text остаётся
	// альтернативой для клиентов без HTML.
	HTML string
}

type Sender interface {
	Send(ctx context.Context, msg Message) error
}
