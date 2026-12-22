package conversations

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/execution"
	"github.com/EinarLogiOskars/commitarium/internal/feature"
)

// Mayka's own chat is outside every project, so the app says with each
// message which project is on screen (MAYKA_EVERYWHERE_PLAN.md, E-D3):
// "deploy this" then needs no name. It is a fact of that turn, told with the
// user's words and shown in full in the state, and is not kept past it.

type viewingKey struct{}

// Viewing marks the message a request sends as written while the user
// looked at a project. Only Mayka's own chat reads it.
func Viewing(ctx context.Context, projectID string) context.Context {
	return context.WithValue(ctx, viewingKey{}, projectID)
}

func viewingIn(ctx context.Context) string {
	viewing, _ := ctx.Value(viewingKey{}).(string)
	return viewing
}

// viewed is the project ctx says the user is looking at, as a chat honours
// it: only Mayka's own chat does, any other being in its project already,
// and a project that is gone (deleted while on screen) counts as none.
func (service *Service) viewed(ctx context.Context, stored record) string {
	viewing := viewingIn(ctx)
	if !isOwnChat(stored.Scope, stored.Chat) || !inProject(viewing) {
		return ""
	}
	if _, err := service.config.Projects.GetByID(ctx, viewing); err != nil {
		return ""
	}
	return viewing
}

// sameView has a turn that runs again see the project its first run saw.
func sameView(ctx context.Context, stored record) context.Context {
	if stored.LastTurn == nil {
		return ctx
	}
	return Viewing(ctx, stored.LastTurn.Viewing)
}

// lookingAt opens a turn's prompt with the project the user is looking at;
// "" for none, or one that is gone.
func (service *Service) lookingAt(ctx context.Context, projectID string) string {
	if projectID == "" {
		return ""
	}
	viewed, err := service.config.Projects.GetByID(ctx, projectID)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("The user is looking at the project “%s” (%s).\n\n", viewed.Name, viewed.ID)
}

// viewedHeading heads the project the user is looking at in her state.
const viewedHeading = "The project the user is looking at"

// maxUnfinished bounds the unfinished work listed under one project, and
// maxRunLooks the runs read to tell it: her every turn waits on these, and a
// project may hold hundreds of work orders nobody started.
const (
	maxUnfinished = 5
	maxRunLooks   = 10
)

// writeUnfinished lists, under a project's line in Mayka's own chat, its
// work that is not finished: running, waiting for the user, or failed
// (E-D2). She reads every project on each turn there, so it is a line each
// and capped; the project in full is for the one the user is looking at.
func (describer StateDescriber) writeUnfinished(ctx context.Context, builder *strings.Builder, projectID string) {
	if describer.Features == nil {
		return
	}
	features, err := describer.Features.List(ctx, projectID)
	if err != nil {
		return
	}
	sort.Slice(features, func(i, j int) bool { return features[i].UpdatedAt.After(features[j].UpdatedAt) })
	listed, looks := 0, 0
	for _, item := range features {
		if (item.Background && !item.PreviewCheck) || item.State.IsTerminal() || item.State == feature.StateDraft {
			continue
		}
		run := ""
		if looks < maxRunLooks && listed < maxUnfinished {
			looks++
			run = describer.runLine(ctx, item)
		}
		if item.State == feature.StateReady && run == "" {
			// Never started: nothing is unfinished yet.
			continue
		}
		if listed == maxUnfinished {
			builder.WriteString("  - …and more unfinished work.\n")
			break
		}
		listed++
		builder.WriteString(fmt.Sprintf("  - unfinished: %q (%s), %s%s\n", item.Title, item.ID, item.State, run))
	}
}

// runLine says in a few words what a work order's newest run is doing or
// waiting for; runNote is the long form, for a project in full.
func (describer StateDescriber) runLine(ctx context.Context, item feature.Feature) string {
	if describer.Runs == nil {
		return ""
	}
	runs, err := describer.Runs.RunsForFeature(ctx, item.ID)
	if err != nil {
		return ""
	}
	run, ok := newest(runs)
	if !ok {
		return ""
	}
	note := "; run " + string(run.Status)
	if run.WaitKind != "" && run.Status == execution.RunStatusWaitingForUser {
		note += " (" + string(run.WaitKind) + ")"
	}
	if reason := firstLine(run.Reason); reason != "" && run.Status != execution.RunStatusRunning {
		note += ": " + reason
	}
	return note
}
