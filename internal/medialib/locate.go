package medialib

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/songtianlun/diarum/internal/logger"
	"github.com/songtianlun/diarum/internal/store"
)

const (
	locateInterval     = 10 * time.Minute
	locateStartupDelay = 20 * time.Second
	locateBatch        = 100
	// maxLocateFailures ends a user's run once this many photos in a row
	// could not be read: their storage is most likely down.
	maxLocateFailures = 5
)

// Locator finds out where photos were taken. New uploads are read as part of
// their processing; the locator covers everything else in the background:
// photos from before the map existed, imported or restored ones, and ones
// whose storage was unreachable at the time.
type Locator struct {
	store *store.Store
	now   func() time.Time
	// startDelay and interval pace Start.
	startDelay time.Duration
	interval   time.Duration

	// running keeps a scheduled and a requested run off the same user.
	mu      sync.Mutex
	running map[string]bool
	wg      sync.WaitGroup
}

// NewLocator creates a locator. Call Start to run it on its schedule.
func NewLocator(s *store.Store) *Locator {
	return &Locator{store: s, now: time.Now, startDelay: locateStartupDelay, interval: locateInterval, running: make(map[string]bool)}
}

// Start scans shortly after startup and then at regular intervals, until ctx
// ends. A scan with nothing to do is a single query per user.
func (l *Locator) Start(ctx context.Context) {
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		timer := time.NewTimer(l.startDelay)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			l.RunAll(ctx)
			timer.Reset(l.interval)
		}
	}()
}

// Wait blocks until runs started by Start or Request have ended.
func (l *Locator) Wait() {
	l.wg.Wait()
}

// RunAll scans the photos of every user who did not turn that off.
func (l *Locator) RunAll(ctx context.Context) {
	owners, err := l.store.MediaOwners()
	if err != nil {
		logger.Error("[PhotoMap] could not list media owners: %v", err)
		return
	}
	for _, owner := range owners {
		if ctx.Err() != nil {
			return
		}
		enabled, err := l.store.AutoLocate(owner)
		if err != nil {
			logger.Error("[PhotoMap] reading the settings of %s failed: %v", owner, err)
			continue
		}
		if enabled {
			l.RunUser(ctx, owner)
		}
	}
}

// Request starts a run for one user now, in the background, including photos
// that are waiting for another try. It does nothing while one is running.
func (l *Locator) Request(ctx context.Context, userID string) error {
	if l.Running(userID) {
		return nil
	}
	if err := l.store.RetryFailedLocations(userID); err != nil {
		return err
	}
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		l.RunUser(ctx, userID)
	}()
	return nil
}

// Running reports whether the user's photos are being scanned right now.
func (l *Locator) Running(userID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.running[userID]
}

// RunUser reads the location of every photo of a user that is due, one at a
// time, and returns how many were read and how many failed.
func (l *Locator) RunUser(ctx context.Context, userID string) (read, failed int) {
	l.mu.Lock()
	if l.running[userID] {
		l.mu.Unlock()
		return 0, 0
	}
	l.running[userID] = true
	l.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			logger.Error("[PhotoMap] scan for %s panicked: %v", userID, r)
		}
		l.mu.Lock()
		delete(l.running, userID)
		l.mu.Unlock()
		if read+failed > 0 {
			logger.Info("[PhotoMap] scan for %s: read=%d failed=%d", userID, read, failed)
		}
	}()

	// Every photo handled is recorded and no longer due, so the batches run
	// out. The time is fixed so that failures wait for a later run.
	now := l.now()
	inARow := 0
	for {
		batch, err := l.store.UnlocatedMedia(userID, now, locateBatch)
		if err != nil {
			logger.Error("[PhotoMap] listing photos of %s failed: %v", userID, err)
			return read, failed
		}
		if len(batch) == 0 {
			return read, failed
		}
		for _, media := range batch {
			if ctx.Err() != nil {
				return read, failed
			}
			err := l.store.LocateMedia(ctx, media)
			if errors.Is(err, store.ErrLocateRecord) {
				logger.Error("[PhotoMap] %v", err)
				return read, failed
			}
			if err == nil {
				read++
				inARow = 0
				continue
			}
			failed++
			logger.Warn("[PhotoMap] reading photo %s failed, will retry: %v", media.ID, err)
			// A single missing file says nothing about the storage.
			if !errors.Is(err, os.ErrNotExist) {
				inARow++
			}
			if inARow >= maxLocateFailures {
				logger.Warn("[PhotoMap] storage of %s looks unavailable, continuing later", userID)
				return read, failed
			}
		}
	}
}
