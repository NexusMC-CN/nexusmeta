package repository

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"time"
)

// Recovery is private writer state. RawMessage lets a bad marker remain
// unrecovered without discarding the original public failure's at/code.
type failureRecord struct {
	Failure
	RecoveredBySnapshot json.RawMessage `json:"recovered_by_snapshot,omitempty"`
}

func (f failureRecord) recovered() bool {
	var id string
	return !f.At.IsZero() && f.Code != "" && json.Unmarshal(f.RecoveredBySnapshot, &id) == nil && idPattern.MatchString(id)
}

// Called only after a catalog index and its directory sync have succeeded, with
// the same writer lock still held. Reports must never acknowledge a sync failure.
func (s *Store) recoverFailure(ctx context.Context, snapshotID string) error {
	b, e := s.readContext(ctx, "failure.json")
	if errors.Is(e, fs.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	var f failureRecord
	if e = json.Unmarshal(b, &f); e != nil {
		return e
	}
	if f.recovered() {
		return nil
	}
	f.RecoveredBySnapshot = encode(snapshotID)
	if e = s.atomicContext(ctx, "failure.json", encode(f)); e != nil {
		// A rename may already be visible if its directory sync failed. Make one
		// bounded attempt to restore the previous failure independently of caller
		// cancellation. Continued filesystem failures can still leave the result
		// unknown; never claim that this best effort proves rollback durability.
		restore, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		return errors.Join(e, s.atomicContext(restore, "failure.json", b))
	}
	return nil
}
