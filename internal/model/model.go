// Package model holds the chat and message types shared by store, engine and UI.
package model

type Chat struct {
	JID         string `json:"jid"`
	Name        string `json:"name"`
	LastPreview string `json:"lastPreview"`
	LastTS      int64  `json:"lastTS"`
	Unread      int    `json:"unread"`
	Pinned      bool   `json:"pinned"`
	Muted       bool   `json:"muted"`
	Archived    bool   `json:"archived"`
	IsGroup     bool   `json:"isGroup"`
}

// Message status values.
const (
	StatusFailed    = -1 // send failed (or the app quit mid-send); a late ack still raises it
	StatusPending   = 0
	StatusSent      = 1
	StatusDelivered = 2
	StatusRead      = 3
)

type Message struct {
	ID         string `json:"id"`
	ChatJID    string `json:"chat"`
	SenderJID  string `json:"sender"`
	SenderName string `json:"senderName"`
	FromMe     bool   `json:"fromMe"`
	TS         int64  `json:"ts"`   // unix seconds
	Kind       string `json:"kind"` // "text", "unsupported" (M1); M2/M3 add more
	Text       string `json:"text"` // body, or a placeholder like "[sticker]"
	QuotedID   string `json:"quotedId"`
	// QuotedSender/QuotedText: who and what the reply quotes, as sent with it
	// (the quoted message itself may be older than what is stored).
	QuotedSender string     `json:"quotedSender,omitempty"`
	QuotedText   string     `json:"quotedText,omitempty"`
	Reactions    []Reaction `json:"reactions,omitempty"`
	Votes        []Vote     `json:"votes,omitempty"` // polls only
	Forwarded    bool       `json:"forwarded"`
	Edited       bool       `json:"edited"`
	Revoked      bool       `json:"revoked"`
	Status       int        `json:"status"`
	Extra        string     `json:"extra"` // kind-specific JSON (media/poll/location...)
	Media        []byte     `json:"-"`     // media sub-message (protobuf), for downloading
}

type Reaction struct {
	Sender string `json:"sender"`
	Emoji  string `json:"emoji"`
	FromMe bool   `json:"fromMe"`
}

type Vote struct {
	Voter   string   `json:"voter"`
	Options []string `json:"options"`
	FromMe  bool     `json:"fromMe"`
}

// Member is one participant of a group, for the info screen.
type Member struct {
	JID   string `json:"jid"`
	Name  string `json:"name"`
	Admin bool   `json:"admin"`
	Me    bool   `json:"me"`
}

// Info is what the info screen shows about a chat or a person.
type Info struct {
	JID     string   `json:"jid"`
	Name    string   `json:"name"`
	Phone   string   `json:"phone,omitempty"`
	About   string   `json:"about,omitempty"`
	IsGroup bool     `json:"isGroup"`
	Created int64    `json:"created,omitempty"`
	Members []Member `json:"members,omitempty"`
}
