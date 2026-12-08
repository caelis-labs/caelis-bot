package eventcallback

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"time"
)

// Service coordinates the durable callback store and its loopback HTTP ingress.
type Service struct {
	store     *Store
	server    *Server
	closeOnce sync.Once
	closeErr  error
}

// Start opens the durable callback store under root and binds the loopback HTTP listener.
func Start(root string, opts Options) (*Service, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("callback service requires an absolute root directory")
	}
	store, err := Open(filepath.Join(root, "event-callbacks.sqlite"), opts)
	if err != nil {
		return nil, err
	}
	server, err := Listen(store, filepath.Join(root, "event-callback-listener.json"))
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	return &Service{store: store, server: server}, nil
}

func (s *Service) Store() *Store { return s.store }
func (s *Service) Addr() string  { return s.server.Addr() }
func (s *Service) DeliveryURL(ticketID string) string {
	return s.server.DeliveryURL(ticketID)
}
func (s *Service) MaxBodyBytes() int { return s.store.Options().MaxBodyBytes }

func (s *Service) RegisterWakeNotifier(provider string, notify func()) func() {
	return s.store.RegisterWakeNotifier(provider, notify)
}

func (s *Service) Register(provider string, req RegisterRequest) (Registration, string, error) {
	reg, err := s.store.Register(provider, req)
	if err != nil {
		return Registration{}, "", err
	}
	return reg, s.server.DeliveryURL(reg.Ticket.TicketID), nil
}

func (s *Service) Remove(provider, callbackID string) error {
	return s.store.Remove(provider, callbackID)
}

func (s *Service) ListTickets(provider string) ([]Ticket, error) {
	return s.store.ListTickets(provider)
}

func (s *Service) GetTicket(provider, callbackID string) (Ticket, bool, error) {
	return s.store.GetTicket(provider, callbackID)
}

func (s *Service) UnreadCount(provider string) (int, error) {
	return s.store.UnreadCount(provider)
}

func (s *Service) ListInbox(provider string) ([]LetterSummary, error) {
	return s.store.ListInbox(provider)
}

func (s *Service) ReadLetterPage(provider, callbackID, cursor string, maxBytes int) (LetterPage, error) {
	return s.store.ReadLetterPage(provider, callbackID, cursor, maxBytes)
}

func (s *Service) ConfirmLetterRange(provider, callbackID, receiptID string, start, end, totalBytes int, reset bool) (bool, error) {
	return s.store.ConfirmLetterRange(provider, callbackID, receiptID, start, end, totalBytes, reset)
}

func (s *Service) NextCheck(provider string, now time.Time) time.Time {
	return s.store.NextCheck(provider, now)
}

func (s *Service) Tick(ctx context.Context, provider string, now time.Time, d WakeDelivery) error {
	return s.store.Tick(ctx, provider, now, d)
}

func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		serverErr := s.server.Close()
		storeErr := s.store.Close()
		s.closeErr = errors.Join(serverErr, storeErr)
	})
	return s.closeErr
}
