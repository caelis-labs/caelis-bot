package workerpeer

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/workerread"
)

type resultReadReceipt struct {
	grant         authenticatedGrant
	task, runtime string
	expires       time.Time
	read          *workerread.Scope
}

// These receipts only connect the existing state and history reads to one
// delivery confirmation. They never enter the ledger or recover after restart.
func (s *Server) keepResultRead(ctx context.Context, peer string, in Request, read *workerread.Scope) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	grant, ok := s.resultReadGrantLocked(ctx, peer, in)
	if !ok {
		return ""
	}
	now := time.Now()
	for token, receipt := range s.resultReads {
		if !now.Before(receipt.expires) {
			delete(s.resultReads, token)
		}
	}
	if len(s.resultReads) >= 128 {
		return ""
	}
	if s.resultReads == nil {
		s.resultReads = make(map[string]resultReadReceipt)
	}
	token := rand.Text()
	s.resultReads[token] = resultReadReceipt{grant: grant, task: in.ID, runtime: in.Runtime, expires: now.Add(45 * time.Second), read: read}
	return token
}

func (s *Server) takeResultRead(ctx context.Context, peer string, in Request, confirmation bool) *workerread.Scope {
	if in.ResultReceipt == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	receipt, ok := s.resultReads[in.ResultReceipt]
	if !ok {
		return nil
	}
	if !time.Now().Before(receipt.expires) {
		delete(s.resultReads, in.ResultReceipt)
		return nil
	}
	grant, valid := s.resultReadGrantLocked(ctx, peer, in)
	if !valid || grant != receipt.grant || in.ID != receipt.task || in.Runtime != receipt.runtime || confirmation != (receipt.read.Confirm != nil) {
		return nil
	}
	delete(s.resultReads, in.ResultReceipt)
	return receipt.read
}

func (s *Server) resultReadGrantLocked(ctx context.Context, peer string, in Request) (authenticatedGrant, bool) {
	proof, ok := ctx.Value(authenticatedGrantKey{}).(authenticatedGrant)
	current, granted := s.state.Grants[peer]
	bound := s.state.Bindings[peer][in.ID]
	return proof, ctx.Err() == nil && ok && granted && !current.Revoked && current.Hash == proof.Hash && proof.Peer == peer &&
		bound != "" && bound == in.Runtime && !s.state.Preparations[peer][in.ID] && s.owners[peer+"\x00"+bound] != nil
}
