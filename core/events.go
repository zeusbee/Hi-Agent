package core

type Event struct {
	Type     string    `json:"type"`
	Messages []Message `json:"messages,omitempty"`
	Text     string    `json:"text,omitempty"`
	Usage    *Usage    `json:"usage,omitempty"`
}
