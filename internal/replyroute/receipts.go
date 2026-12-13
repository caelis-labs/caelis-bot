package replyroute

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
	_ "modernc.org/sqlite"
)

// Keep a bounded hot checkpoint. An indexed, fixed-size receipt digest is
// still needed for each older accepted ID: forgetting it would authorize replay.
const (
	acceptedLimit = 256
	archiveBatch  = 64
)

func (s *Store) openArchive() (*sql.DB, error) {
	path := filepath.Join(filepath.Dir(s.path), "reply-receipts.sqlite")
	if !s.state.Archived {
		if err := localstate.EnsurePrivateDirectory(filepath.Dir(path)); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		err = localstate.ProtectOpenFile(f)
		if closeErr := f.Close(); err != nil || closeErr != nil {
			return nil, errors.Join(err, closeErr)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("invalid resident reply receipt index")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func bindingDigest(in input) [32]byte {
	return sha256.Sum256([]byte(in.Session + "\x00" + in.Endpoint.Channel + "\x00" + in.Endpoint.Binding))
}

func (s *Store) archivedReceipt(id string, in input) (api.Receipt, error) {
	db, err := s.openArchive()
	if err != nil {
		return api.Receipt{}, err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	key := sha256.Sum256([]byte(id))
	var binding []byte
	err = db.QueryRowContext(ctx, "SELECT binding FROM receipts WHERE id = ?", key[:]).Scan(&binding)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Receipt{}, nil
	}
	if err != nil {
		return api.Receipt{}, err
	}
	// Accepted inputs retain a route for their original session. Older
	// archives store only the binding digest, so match that exact digest
	// against known owners without changing the authenticated endpoint.
	// This runs only for a hit on the indexed request ID.
	for owner := range s.state.Routes {
		in.Session = owner
		want := bindingDigest(in)
		if slices.Equal(binding, want[:]) {
			return api.Receipt{ID: id, Outcome: "accepted", ChatOwner: owner}, nil
		}
	}
	return api.Receipt{ID: id, Outcome: "rejected"}, nil
}

func (s *Store) compactAccepted() error {
	// Count still-unresolved inputs separately; none may be evicted.
	if len(s.state.Inputs) <= acceptedLimit {
		return nil
	}
	var ids []string
	for id, in := range s.state.Inputs {
		if in.Accepted {
			ids = append(ids, id)
		}
	}
	if len(ids) <= acceptedLimit {
		return nil
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Compare(s.state.Inputs[a].Order, s.state.Inputs[b].Order)
	})
	ids = ids[:len(ids)-acceptedLimit+archiveBatch]
	db, err := s.openArchive()
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !s.state.Archived {
		if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS receipts (id BLOB PRIMARY KEY, binding BLOB NOT NULL) WITHOUT ROWID`); err != nil {
			return err
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		key, binding := sha256.Sum256([]byte(id)), bindingDigest(s.state.Inputs[id])
		if _, err := tx.ExecContext(ctx, `INSERT INTO receipts (id, binding) VALUES (?, ?) ON CONFLICT(id) DO NOTHING`, key[:], binding[:]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// The index is durable before removing the only other copy. If the JSON
	// write fails or is interrupted, a restart can repeat this transaction.
	s.state.Archived = true
	for _, id := range ids {
		delete(s.state.Inputs, id)
	}
	return nil
}
