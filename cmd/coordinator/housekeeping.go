package main

import (
	"context"
	"log"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/toolchain"
)

const (
	// firstTidy lets a starting stack settle before anything is removed;
	// it is short because a desktop stack stops with the app.
	firstTidy = 10 * time.Minute
	tidyEvery = 12 * time.Hour
)

type runtimePruner interface {
	PruneRuntimes(ctx context.Context, recordPath string) ([]toolchain.PrunedRuntime, error)
}

type leftWorkspaceRemover interface {
	RemoveLeftWorkspaces(ctx context.Context) error
}

// tidy is one housekeeping pass of the coordinator: it removes the runtime
// versions no project asks for any more, and the working directories of
// chat sessions no chat is in. Both only ever grew. runtimeRecord is where
// the pass keeps when it first saw each runtime unused: beside the
// coordinator's database, where no agent can write. chats is nil when the
// assistant is not set up.
func tidy(ctx context.Context, runtimes runtimePruner, runtimeRecord string, chats leftWorkspaceRemover) {
	pruned, err := runtimes.PruneRuntimes(ctx, runtimeRecord)
	if err != nil {
		log.Printf("tidy the runtimes: %v", err)
	}
	for _, runtime := range pruned {
		log.Printf("tidied the runtimes: %s %s, which no project has asked for in a week", runtime.Tool, runtime.Version)
	}
	if chats == nil {
		return
	}
	if err := chats.RemoveLeftWorkspaces(ctx); err != nil {
		log.Printf("tidy the chats' working directories: %v", err)
	}
}
