// Package eventcallback owns local one-shot event callback tickets, durable
// unread letters, fixed-window wake coalescing, rate limiting, and the
// write-only loopback HTTP ingress listener.
package eventcallback

import (
	"context"
	"errors"
	"time"
)

const (
	StatusPending   = "pending"
	StatusDelivered = "delivered"
	StatusRead      = "read"
	StatusRevoked   = "revoked"
	StatusExpired   = "expired"
)

const (
	DefaultMaxActiveTickets      = 64
	DefaultMaxUnreadLetters      = 64
	DefaultMaxUnreadBytes        = 4 << 20   // 4 MiB per provider
	DefaultMaxBodyBytes          = 256 << 10 // 256 KiB per letter
	DefaultTicketTTL             = 24 * time.Hour
	MinTicketTTL                 = 30 * time.Second
	MaxTicketTTL                 = 7 * 24 * time.Hour
	DefaultUnreadLetterRetention = 7 * 24 * time.Hour
	DefaultSettledRetention      = 7 * 24 * time.Hour
	DefaultMaxSettledTickets     = 512
	DefaultCoalesceWindow        = 2 * time.Second
	DefaultMinWakeInterval       = 15 * time.Second
	DefaultReadChunkBytes        = 4096
	MinReadChunkBytes            = 256
	MaxReadChunkBytes            = 8192
	MaxReadJSONBudgetBytes       = 24 << 10
)

var (
	ErrInvalidArguments = errors.New("invalid callback arguments")
	ErrIDConflict       = errors.New("callback id already bound with different settings; use a new id")
	ErrTicketLimit      = errors.New("active callback ticket limit reached")
	ErrNotFound         = errors.New("callback not found")
	ErrNotUnread        = errors.New("callback letter is already read or unavailable")
	ErrCursorInvalid    = errors.New("invalid or expired callback read cursor")
	ErrInvalidTicket    = errors.New("invalid callback delivery ticket")
	ErrTicketRevoked    = errors.New("callback delivery ticket was revoked")
	ErrTicketExpired    = errors.New("callback delivery ticket expired")
	ErrTicketUsed       = errors.New("callback delivery ticket already delivered a different payload")
	ErrPayloadTooLarge  = errors.New("callback payload exceeds size limit")
	ErrInvalidPayload   = errors.New("callback payload must be valid UTF-8")
	ErrInboxFull        = errors.New("callback unread inbox count limit reached")
	ErrInboxStorageFull = errors.New("callback unread inbox storage limit reached")
	ErrStoreClosed      = errors.New("callback store is closed")
)

type Options struct {
	Now                   func() time.Time
	MaxActiveTickets      int
	MaxUnreadLetters      int
	MaxUnreadBytes        int
	MaxBodyBytes          int
	DefaultTicketTTL      time.Duration
	UnreadLetterRetention time.Duration
	SettledRetention      time.Duration
	MaxSettledTickets     int
	CoalesceWindow        time.Duration
	MinWakeInterval       time.Duration
}

func (o Options) withDefaults() Options {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MaxActiveTickets <= 0 {
		o.MaxActiveTickets = DefaultMaxActiveTickets
	}
	if o.MaxUnreadLetters <= 0 {
		o.MaxUnreadLetters = DefaultMaxUnreadLetters
	}
	if o.MaxUnreadBytes <= 0 {
		o.MaxUnreadBytes = DefaultMaxUnreadBytes
	}
	if o.MaxBodyBytes <= 0 {
		o.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if o.DefaultTicketTTL <= 0 {
		o.DefaultTicketTTL = DefaultTicketTTL
	}
	if o.UnreadLetterRetention <= 0 {
		o.UnreadLetterRetention = DefaultUnreadLetterRetention
	}
	if o.SettledRetention <= 0 {
		o.SettledRetention = DefaultSettledRetention
	}
	if o.MaxSettledTickets <= 0 {
		o.MaxSettledTickets = DefaultMaxSettledTickets
	}
	if o.CoalesceWindow <= 0 {
		o.CoalesceWindow = DefaultCoalesceWindow
	}
	if o.MinWakeInterval <= 0 {
		o.MinWakeInterval = DefaultMinWakeInterval
	}
	return o
}

type RegisterRequest struct {
	ID             string
	Label          string
	Context        string
	TTLSeconds     int
	Until          string
	OriginRequests []string
}

type Ticket struct {
	Provider    string    `json:"-"`
	ID          string    `json:"id"`
	TicketID    string    `json:"-"`
	Label       string    `json:"label"`
	Context     string    `json:"context,omitempty"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	SettledAt   time.Time `json:"settledAt,omitzero"`
	ReceiptID   string    `json:"receiptId,omitempty"`
	ReceivedAt  time.Time `json:"receivedAt,omitzero"`
	ContentType string    `json:"contentType,omitempty"`
	Bytes       int       `json:"bytes,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
	Unread      bool      `json:"unread"`
}

type Registration struct {
	Ticket        Ticket
	DeliveryToken string // Populated once on initial creation; never persisted in plaintext or re-disclosed.
	Duplicate     bool
}

type DeliveryReceipt struct {
	ReceiptID   string    `json:"receiptId"`
	CallbackID  string    `json:"callbackId"`
	ReceivedAt  time.Time `json:"receivedAt"`
	Bytes       int       `json:"bytes"`
	SHA256      string    `json:"sha256"`
	ContentType string    `json:"contentType,omitempty"`
}

type LetterSummary struct {
	ID          string    `json:"id"`
	Callback    string    `json:"callback"`
	ReceiptID   string    `json:"receiptId"`
	Label       string    `json:"label"`
	ReceivedAt  time.Time `json:"receivedAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	ContentType string    `json:"contentType"`
	Bytes       int       `json:"bytes"`
	SHA256      string    `json:"sha256"`
}

type LetterPage struct {
	ID            string    `json:"id"`
	Callback      string    `json:"callback"`
	ReceiptID     string    `json:"receiptId"`
	Label         string    `json:"label"`
	Context       string    `json:"context,omitempty"`
	ReceivedAt    time.Time `json:"receivedAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
	ContentType   string    `json:"contentType"`
	SHA256        string    `json:"sha256"`
	Offset        int       `json:"offset"`
	End           int       `json:"-"`
	TotalBytes    int       `json:"totalBytes"`
	Body          string    `json:"body"`
	Complete      bool      `json:"complete"`
	NextCursor    string    `json:"nextCursor,omitempty"`
	UntrustedData bool      `json:"untrustedData"`
	ResetRanges   bool      `json:"-"`
}

type ByteRange struct {
	Start int `json:"s"`
	End   int `json:"e"`
}

type Wake struct {
	ID             string
	Text           string
	UnreadCount    int
	OriginRequests []string
}

type WakeDelivery struct {
	Ready   func() bool
	Submit  func(context.Context, Wake) (string, error)
	Receipt func(string) string
	Settled func([]string)
}
