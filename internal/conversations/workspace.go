package conversations

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// A workspace's chat sees and acts on its projects (ONE_MAYKA_PLAN.md,
// Decision 3, W2): every action on a project names one of the workspace's
// projects in project_id, and it is applied exactly as if that project's own
// chat had proposed it: that project's hard limits, queues, safety cap and
// apply lock. Its card stays in the workspace's chat, where she proposed it.

// Member answers why projectID is not one of the workspace's projects, or
// nil when it is.
func Member(ctx context.Context, projects ProjectReader, groupID, projectID string) error {
	if projectID == "" {
		return errors.New("an action on a project names it in project_id, one of this workspace's projects")
	}
	stored, err := projects.GetByID(ctx, projectID)
	if errors.Is(err, project.ErrNotFound) {
		return fmt.Errorf("there is no project %s", projectID)
	} else if err != nil {
		return err
	}
	if stored.GroupID != groupID {
		return fmt.Errorf("“%s” (%s) is not in this workspace", stored.Name, projectID)
	}
	return nil
}

// checkProject checks the project an action names against the chat it is
// proposed in, and answers why the chat cannot carry it; "" when it can. A
// project's own chat acts only on its project, so project_id names that
// project or none, and is cleared, as at the top level. In a workspace's
// chat an action on a project names one of its projects; one that needs
// none has it cleared.
func (service *Service) checkProject(ctx context.Context, scope string, action *featureartifact.AssistantAction) string {
	if !IsGroup(scope) {
		if action.ProjectID != "" && action.ProjectID != scope {
			return "this chat acts only in its own project; leave project_id empty"
		}
		action.ProjectID = ""
		return ""
	}
	may, needs := InGroup(*action)
	if !may {
		return strings.ReplaceAll(string(action.Type), "_", " ") + " is done in a project's own chat, not a workspace's"
	}
	if !needs {
		action.ProjectID = ""
		return ""
	}
	if err := Member(ctx, service.config.Projects, scope, action.ProjectID); err != nil {
		return err.Error()
	}
	return ""
}

// projectOf is the project an action acts on: the one it names, from a
// workspace's chat, or else the chat's own scope.
func projectOf(scope string, action featureartifact.AssistantAction) string {
	if IsGroup(scope) && action.ProjectID != "" {
		return action.ProjectID
	}
	return scope
}

// groupTargets are the workspace's projects its chats' waiting actions name,
// for the watcher to look at each. A taken action whose project has left
// the workspace is left for the user, with why.
func (service *Service) groupTargets(ctx context.Context, group string) []string {
	chats, err := service.chatsOf(group)
	if err != nil {
		return nil
	}
	targets := make([]string, 0)
	for _, chat := range chats {
		stored, done, err := service.open(group, chat.ID)
		if err != nil {
			continue
		}
		now, changed := service.now(), false
		for index := range stored.Actions {
			action := &stored.Actions[index]
			if action.Status != ActionProposed || action.AutoTried || action.ProjectID == "" {
				continue
			}
			if err := Member(ctx, service.config.Projects, group, action.ProjectID); err != nil {
				if taken(*action) {
					action.Queued, action.AutoTried = false, true
					action.LeftForUser, action.LeftReason = true, capitalized(err.Error())+"."
					stored.addEvent(fmt.Sprintf("Mayka left %s for you: %v.", actionName(action.AssistantAction), err), now)
					changed = true
				}
				continue
			}
			if !slices.Contains(targets, action.ProjectID) {
				targets = append(targets, action.ProjectID)
			}
		}
		if changed {
			stored.UpdatedAt = now
			if err := service.write(stored); err != nil {
				log.Printf("leave actions of %s for the user: %v", group, err)
			}
		}
		done()
	}
	return targets
}

// readProject reads a project's actions as readEvery does, with those its
// workspace's chats name it in among the other chats' (elsewhere).
func (service *Service) readProject(ctx context.Context, scope string) (record, error) {
	stored, err := service.readEvery(scope)
	if err != nil {
		return record{}, err
	}
	if group := service.groupOf(ctx, scope); group != "" {
		if shared, err := service.readEvery(group); err == nil {
			for _, action := range shared.everyAction() {
				if action.ProjectID == scope {
					stored.elsewhere = append(stored.elsewhere, action)
				}
			}
		}
	}
	return stored, nil
}
