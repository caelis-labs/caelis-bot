package backend

import (
	"context"
	"errors"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/replyroute"
	"github.com/caelis-labs/caelis-bot/internal/screeninput"
)

func ConfigureScreenMedia(s *Service, path string) error {
	s.screenMedia, s.screenMediaError = screeninput.OpenMedia(path)
	return s.screenMediaError
}
func (s *Service) ScreenImage(id string, thumbnail bool) (string, error) {
	return s.screenMedia.DataURL(id, thumbnail)
}
func ScreenImageBytes(s *Service, id string) ([]byte, error) {
	data, _, err := s.screenMedia.Bytes(id, false)
	return data, err
}
func OriginalScreenImage(s *Service, id string) (api.InputFile, []byte, error) {
	return s.screenMedia.OriginalFile(id)
}
func ScreenMediaStorage(s *Service, clean bool, trash func(string) error) (api.AttachmentStorage, error) {
	return s.screenMedia.Storage(clean, trash)
}

// ScreenReceipt reconciles only the capture's original ID. A checkpointed
// refusal may never have appeared in the foreground's LastReceipt.
func ScreenReceipt(s *Service, id string) api.Receipt {
	s.admission.RLock()
	defer s.admission.RUnlock()
	if id == "" || s.restarting || s.setupRequired {
		return api.Receipt{}
	}
	var result api.Receipt
	for _, engine := range s.chatEngines() {
		var r api.Receipt
		if reader, ok := engine.(api.SubmissionReceiptReader); ok {
			r = reader.ReadSubmissionReceipt(id)
		}
		if r.ID == "" || r.Outcome == "unknown" {
			// Native user echoes also prove delivery. Never use Service's outbox.
			if observed := draftReceipt(engine.Snapshot(), id); observed.ID == id && (r.ID == "" || observed.Outcome == "accepted") {
				r = observed
			}
		}
		if r.ID == id {
			if result.ID != "" {
				return api.Receipt{}
			}
			result = r
		}
	}
	return result
}

func (s *Service) ImageInput(ctx context.Context) (api.ImageInputCapability, error) {
	s.admission.RLock()
	defer s.admission.RUnlock()
	if s.restarting || s.setupRequired {
		return api.ImageInputCapability{State: "unknown"}, nil
	}
	if p, ok := s.currentEngine().(api.ImageInputProvider); ok {
		return p.ImageInput(ctx)
	}
	return api.ImageInputCapability{State: "unknown"}, nil
}

// SubmitScreen is wired only to the native capture owner; no renderer-supplied
// path is accepted. It does not consume or replace the ordinary composer draft.
func SubmitScreen(ctx context.Context, s *Service, input api.Submission, files []api.InputFile) (api.Receipt, error) {
	defer s.beginUserActivity()()
	s.admission.RLock()
	defer s.admission.RUnlock()
	r := api.Receipt{ID: input.ID, Outcome: "rejected"}
	if s.restarting || s.setupRequired {
		return r, errors.New("runtime setup required")
	}
	p, ok := s.currentEngine().(api.ImageInputProvider)
	if !ok {
		return r, errors.New("image input capability unavailable")
	}
	input.ScreenInput = true
	input.FileIDs, input.ReferenceIDs = nil, nil
	ctx, slot, prior := reserveSteer(ctx, s.currentEngine(), input)
	if prior.ID != "" {
		return prior, nil
	}
	if slot != nil {
		defer slot.Release()
	}
	capability, err := p.ImageInput(ctx)
	if err != nil || capability.State != "supported" {
		return r, errors.New("the current Bot model does not confirm image input support")
	}
	if s.screenMediaError != nil {
		return r, errors.New("screen image storage unavailable")
	}
	if s.screenMedia != nil {
		if err := s.screenMedia.Save(input.ID, files); err != nil {
			return r, err
		}
	}
	if slot != nil {
		ctx, r = s.waitSteer(ctx, slot, input, files)
		if r.ID != "" {
			return r, nil
		}
	} else {
		s.stageOutgoing(input, files)
	}
	r, err = s.submit(replyroute.FromLocal(ctx), input, files)
	s.finishOutgoing(input.ID, r)
	return r, err
}
