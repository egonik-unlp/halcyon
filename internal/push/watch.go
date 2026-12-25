package push

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"
)

// Watcher pushes from the local web server: it watches the store revision and, once the revision
// has not moved for Settle, pushes if it is not the one last pushed. Edits made in a burst go out
// together. A failed push waits before trying again, longer each time, and says so once.
type Watcher struct {
	Root string
	Src  Source
	// Log gets one line per push and per new error.
	Log io.Writer
	// Every is how often the revision is read (default 2 s); Settle is how long it must stay still
	// (default 10 s).
	Every, Settle time.Duration

	mu     sync.Mutex
	status WatchStatus
}

// WatchStatus is what the web server reports at /api/push.
type WatchStatus struct {
	Configured bool `json:"configured"`
	// Revision is the store's; PushedRevision the one the companion has (or was found to need no push).
	Revision       int64 `json:"revision"`
	PushedRevision int64 `json:"pushedRevision"`
	// ShownRevision is the revision the companion's page names: the last push that sent something.
	ShownRevision int64  `json:"shownRevision,omitempty"`
	PushedAt      string `json:"pushedAt,omitempty"`
	// Pending: the store moved since the last push and a push will follow.
	Pending bool   `json:"pending"`
	Pushing bool   `json:"pushing"`
	Error   string `json:"error,omitempty"`
	// FailedAt is when the push that set Error failed.
	FailedAt string `json:"failedAt,omitempty"`
}

// Status is the watcher's view now.
func (w *Watcher) Status() WatchStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status
}

func (w *Watcher) set(f func(s *WatchStatus)) {
	w.mu.Lock()
	f(&w.status)
	w.mu.Unlock()
}

// Run watches until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	every, settle := w.Every, w.Settle
	if every <= 0 {
		every = 2 * time.Second
	}
	if settle <= 0 {
		settle = 10 * time.Second
	}
	var (
		seen      int64 = -1
		movedAt   time.Time
		retryAt   time.Time
		backoff   = time.Minute
		lastError string
	)
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		now := time.Now()
		rev, err := w.Src.Revision(ctx)
		if err == nil && rev != seen {
			seen, movedAt = rev, now
		}
		_, configured, cfgErr := LoadConfig(w.Root)
		rec := ReadRecord(w.Root)
		pending := configured && err == nil && (rec.Revision != rev || rec.Head == "")
		w.set(func(s *WatchStatus) {
			s.Configured, s.Revision, s.PushedRevision, s.ShownRevision, s.PushedAt, s.Pending = configured, seen, rec.Revision, rec.Shown, rec.PushedAt, pending
			if cfgErr != nil {
				s.Error = cfgErr.Error()
			} else if lastError == "" {
				s.Error = ""
			}
		})
		if pending && now.Sub(movedAt) >= settle && !now.Before(retryAt) {
			w.set(func(s *WatchStatus) { s.Pushing = true })
			res, err := Push(ctx, w.Root, w.Src, Options{IfChanged: true})
			w.set(func(s *WatchStatus) { s.Pushing = false })
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				if err.Error() != lastError && w.Log != nil {
					fmt.Fprintf(w.Log, "halcyon push: %v (trying again in %s)\n", err, backoff)
				}
				lastError = err.Error()
				w.set(func(s *WatchStatus) { s.Error, s.FailedAt = lastError, stamp(now) })
				retryAt = now.Add(backoff)
				backoff = min(backoff*2, 15*time.Minute)
			default:
				lastError, backoff, retryAt = "", time.Minute, time.Time{}
				if line := res.Line(); line != "" && w.Log != nil {
					fmt.Fprintf(w.Log, "halcyon push: %s\n", line)
				}
				r := ReadRecord(w.Root)
				w.set(func(s *WatchStatus) {
					s.Error, s.FailedAt, s.PushedRevision, s.ShownRevision, s.PushedAt = "", "", r.Revision, r.Shown, r.PushedAt
					s.Pending = r.Revision != seen
				})
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
