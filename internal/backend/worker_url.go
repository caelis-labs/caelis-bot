package backend

import (
	"context"
	"errors"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/lockwait"
)

func (s *Service) workerURLTask(id string) (api.WorkURLChallenge, string, error) {
	owner := s.workerInteractionOwner()
	locator, ok := owner.(interface{ WorkerApprovalTaskID(string) (string, error) })
	if !ok {
		return nil, "", errors.New("worker_url_page_unsupported")
	}
	task, err := locator.WorkerApprovalTaskID(id)
	if err != nil {
		return nil, "", err
	}
	p, ok := owner.(api.WorkURLChallenge)
	if !ok {
		return nil, "", errors.New("worker_url_page_unsupported")
	}
	return p, task, nil
}

// These methods are user UI ports only. They are not registered as Agent/MCP
// tools. The renderer supplies an original request reference, never a target URL.
func (s *Service) ApprovalPage(ctx context.Context, id string) (api.WorkURLPage, error) {
	p, task, err := s.workerURLTask(id)
	if err != nil {
		return api.WorkURLPage{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return p.ReadWorkURL(ctx, task, id)
}
func (s *Service) SubmitApprovalPage(ctx context.Context, id, request, revision string, values map[string]string) (api.WorkURLReceipt, error) {
	defer s.beginInteraction()()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	// Keep this bounded submission inside admission until the owner records
	// its receipt. A read of an earlier receipt needs no such lock.
	if err := lockwait.RLock(ctx, &s.admission); err != nil {
		return api.WorkURLReceipt{RequestID: request, Outcome: "unknown"}, err
	}
	blocked := s.restarting
	if blocked {
		s.admission.RUnlock()
	} else {
		defer s.admission.RUnlock()
	}
	p, task, err := s.workerURLTask(id)
	if err != nil {
		return api.WorkURLReceipt{RequestID: request, Outcome: "unknown"}, err
	}
	in := api.WorkURLSubmission{TaskID: task, ApprovalID: id, RequestID: request, Revision: revision, Values: values}
	if blocked {
		return blockedURLSubmission(ctx, p, in)
	}
	op, err := p.SubmitWorkURL(ctx, in)
	return urlReceipt(op), err
}

// The gate refused this attempt, but the same ID may have already crossed
// the network. Preserve the original receipt and never certify other values.
func blockedURLSubmission(ctx context.Context, p api.WorkURLChallenge, in api.WorkURLSubmission) (api.WorkURLReceipt, error) {
	op, err := p.ReadWorkURLSubmission(ctx, in.TaskID, in.ApprovalID, in.RequestID)
	unknown := api.WorkURLReceipt{RequestID: in.RequestID, Outcome: "unknown"}
	if err != nil || op.TaskID != in.TaskID || op.Kind != api.WorkURLSubmitKind || op.RequestID != in.RequestID {
		return unknown, err
	}
	if op.Outcome == "unknown" && !op.Pending && op.Fingerprint == "" {
		return api.WorkURLReceipt{RequestID: in.RequestID, Outcome: "rejected"}, nil
	}
	expected, err := urlSubmissionFingerprint(p, in)
	if err != nil || expected == "" || op.Fingerprint != expected {
		return unknown, err
	}
	return urlReceipt(op), nil
}

// A router may translate a presentation reference before the native owner
// records the submission. Compare in that owner's namespace on readback.
func urlSubmissionFingerprint(p api.WorkURLChallenge, in api.WorkURLSubmission) (string, error) {
	if router, ok := p.(interface {
		WorkURLSubmissionFingerprint(api.WorkURLSubmission) (string, error)
	}); ok {
		return router.WorkURLSubmissionFingerprint(in)
	}
	return api.WorkFingerprint(in), nil
}

func (s *Service) ApprovalPageOperation(ctx context.Context, id, request string) (api.WorkURLReceipt, error) {
	p, task, err := s.workerURLTask(id)
	if err != nil {
		return api.WorkURLReceipt{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	op, err := p.ReadWorkURLSubmission(ctx, task, id, request)
	return urlReceipt(op), err
}
func urlReceipt(op api.WorkOperation) api.WorkURLReceipt {
	return api.WorkURLReceipt{RequestID: op.RequestID, Fingerprint: op.Fingerprint, Outcome: op.Outcome}
}
