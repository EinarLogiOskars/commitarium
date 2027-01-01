package main

import (
	"context"
	"log"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/housekeeping"
)

const (
	// firstTidy lets a starting stack settle: a restarted worker resumes
	// its attempts and the coordinator catches up with what it missed
	// before anything old is removed.
	firstTidy = 10 * time.Minute
	tidyEvery = 12 * time.Hour
	// journalKeep is how long the journal keeps the events and launch
	// request of an attempt after it ended. The coordinator copies the
	// events as they happen, so this is only a wide margin.
	journalKeep = 30 * 24 * time.Hour
)

// endedTrimmer is what tidy needs of the journal.
type endedTrimmer interface {
	TrimEnded(ctx context.Context, cutoff time.Time) (int64, error)
}

// tidy is one housekeeping pass of an agent's worker: it keeps the agent's
// package caches, Claude Code's old conversation records and the journal
// of attempts that ended long ago from growing for as long as the agent is
// used. It runs beside the agent's turns and removes nothing they use. home
// is empty for a worker without an agent's home.
func tidy(ctx context.Context, journal endedTrimmer, home string, now time.Time) {
	if events, err := journal.TrimEnded(ctx, now.Add(-journalKeep)); err != nil {
		log.Printf("tidy the worker journal: %v", err)
	} else if events > 0 {
		log.Printf("tidied the worker journal: %d events of attempts that ended over 30 days ago", events)
	}
	if home == "" {
		return
	}
	if caches := housekeeping.TrimCaches(ctx, home, now); caches.Entries > 0 {
		log.Printf("tidied the agent's package caches: %d MB unused for two weeks", caches.Bytes>>20)
	}
	if records := housekeeping.TrimRecords(ctx, home, now); records.Entries > 0 {
		log.Printf("tidied the agent's old conversation records: %d MB untouched for 30 days", records.Bytes>>20)
	}
}
