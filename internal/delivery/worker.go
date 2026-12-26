package delivery

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Nbilfr/sampai/internal/store"
)

const (
	reclaimEvery = 10 * time.Second
	idleMax      = 30 * time.Second
	errorPause   = 2 * time.Second
)

// Worker claims due deliveries and sends them. Any number of workers can run
// against the same database.
type Worker struct {
	Store   *store.Store
	Sender  Sender
	Slots   int           // requests in flight at once
	Lease   time.Duration // must be longer than the client's timeout
	Log     *slog.Logger
	wake    chan struct{}
	started sync.Once
}

func (w *Worker) init() { w.started.Do(func() { w.wake = make(chan struct{}, 1) }) }

// Wake makes the worker look for work now instead of at its next due time.
func (w *Worker) Wake() {
	w.init()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run works until ctx ends and then waits for the requests in flight, so a
// normal shutdown leaves no leases behind.
func (w *Worker) Run(ctx context.Context) {
	w.init()
	var running sync.WaitGroup
	defer running.Wait()
	free := make(chan struct{}, w.Slots)
	var reclaimed time.Time

	for ctx.Err() == nil {
		if time.Since(reclaimed) >= reclaimEvery {
			if n, err := w.Store.Reclaim(ctx); err != nil {
				w.fail(ctx, "reclaim", err)
				continue
			} else if n > 0 {
				w.Log.Warn("took back deliveries from a lost worker", "count", n)
			}
			reclaimed = time.Now()
		}

		wait := idleMax
		if room := w.Slots - len(free); room > 0 {
			jobs, err := w.Store.Claim(ctx, room, w.Lease)
			if err != nil {
				w.fail(ctx, "claim", err)
				continue
			}
			for _, j := range jobs {
				free <- struct{}{}
				running.Go(func() {
					w.deliver(context.WithoutCancel(ctx), j)
					<-free
					w.Wake()
				})
			}
			if len(jobs) == room {
				continue
			}
			if wait, err = w.Store.NextDue(ctx, idleMax); err != nil {
				w.fail(ctx, "next due", err)
				continue
			}
			// Work that is due but was not given out waits for a slot of its
			// endpoint or a lock of another worker.
			wait = max(wait, 200*time.Millisecond)
		}
		select {
		case <-ctx.Done():
		case <-w.wake:
		case <-time.After(min(wait, reclaimEvery)):
		}
	}
}

func (w *Worker) fail(ctx context.Context, what string, err error) {
	if ctx.Err() != nil {
		return
	}
	w.Log.Error("worker", "step", what, "error", err)
	select {
	case <-ctx.Done():
	case <-time.After(errorPause):
	}
}

func (w *Worker) deliver(ctx context.Context, j store.Job) {
	r := w.Sender.Send(ctx, j.URL, j.MessageID, j.Body, j.Secrets)
	// Losing the result means sending again, so try for a while. After the
	// lease has run out another worker is responsible.
	for pause := 100 * time.Millisecond; pause < 5*time.Second; pause *= 2 {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := w.Store.Complete(c, j, r)
		cancel()
		if err == nil {
			return
		}
		w.Log.Error("record result", "delivery", j.ID, "error", err)
		time.Sleep(pause)
	}
}
