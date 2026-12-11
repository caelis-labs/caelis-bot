package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/telegram"
)

func (s *Service) TelegramStatus() telegram.Status {
	if s.telegram == nil {
		return telegram.Status{Issue: "unavailable"}
	}
	return s.telegram.Status()
}
func (s *Service) ConnectTelegram(token string, takeOver bool) (telegram.Status, error) {
	if s.telegram == nil {
		return s.TelegramStatus(), errors.New("unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return s.telegram.Connect(ctx, token, takeOver)
}
func (s *Service) ConfirmTelegram(confirmationID string) (telegram.Status, error) {
	if s.telegram == nil {
		return s.TelegramStatus(), errors.New("unavailable")
	}
	return s.telegram.Confirm(confirmationID)
}
func (s *Service) DisconnectTelegram() (telegram.Status, error) {
	if s.telegram == nil {
		return s.TelegramStatus(), errors.New("unavailable")
	}
	return s.telegram.Disconnect()
}
func (s *Service) ForgetTelegram(target string) (telegram.Status, error) {
	if s.telegram == nil {
		return s.TelegramStatus(), errors.New("unavailable")
	}
	status, err := s.telegram.Forget(target)
	if err != nil && status.RemovalID == "" {
		var rejected *api.ActionRejectedError
		if errors.As(err, &rejected) {
			return status, err
		}
		// The checkpoint failed before credential cleanup could be dispatched.
		return status, &api.ActionRejectedError{Code: "storage"}
	}
	// The status records any remaining cleanup on a durably removed connection.
	return status, nil
}
func (s *Service) FinishTelegramRemoval(removalID string) (telegram.Status, error) {
	if s.telegram == nil {
		return s.TelegramStatus(), errors.New("unavailable")
	}
	return s.telegram.FinishRemoval(removalID), nil
}
func (s *Service) OpenTelegramSetup(pair bool) error {
	return openTelegramSetup(s.TelegramStatus(), pair, s.openExternalURL)
}

func openTelegramSetup(status telegram.Status, pair bool, open func(string) error) error {
	url := "https://t.me/BotFather"
	if pair {
		url = status.PairURL
		if url == "" && status.Paired && status.Bot != "" {
			url = "https://t.me/" + status.Bot
		}
		if url == "" {
			return errors.New("pairing_expired")
		}
	}
	// Native app links go through the existing bounded opener, without a token.
	if open == nil {
		return errors.New("unavailable")
	}
	return open(url)
}
