package projection

import (
	"context"
	"time"

	"halcyon/internal/store"
)

// Companion is everything `halcyon push` reads (D13: push reaches the store only through the
// projection): the store revision, the read-only dashboard, and the bytes of the files it names.
type Companion struct{ Store *store.Store }

// Revision is the store revision (D10). Read it before Dashboard: a push then records a revision no
// newer than what it sent, and a change in between is pushed next time.
func (c Companion) Revision(ctx context.Context) (int64, error) { return c.Store.Revision(ctx) }

// Dashboard is the projection the companion shows: the local dashboard's, without its edit controls.
func (c Companion) Dashboard(now time.Time) (*Dashboard, error) {
	return DashboardFromStore(c.Store.R(), now, false)
}

// File is the content of a file the dashboard names.
func (c Companion) File(ref FileRef) ([]byte, error) {
	return store.DocumentBytes(c.Store.R(), ref.Document)
}
