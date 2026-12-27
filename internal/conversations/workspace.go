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
	"github.com/EinarLogiOskars/commitarium/internal/workspace"
)

// A workspace's chat sees and acts on its projects (ONE_MAYKA_PLAN.md,
// Decision 3, W2): every action on a project names one of the workspace's
// projects in project_id, and it is applied exactly as if that project's own
// chat had proposed it: that project's hard limits, queues, safety cap and
// apply lock. Its card stays in the workspace's chat, where she proposed it.

// ErrNotMember is the answer that a project is not one of a workspace's.
var ErrNotMember = errors.New("not one of this workspace's projects")

// notMember is ErrNotMember with why, in her words.
type notMember struct{ why string }

func (err notMember) Error() string { return err.why }
func (notMember) Unwrap() error     { return ErrNotMember }

// Member answers why projectID is not one of the workspace's projects
// (ErrNotMember), or nil when it is. Any other error means it could not be
// told now.
func Member(ctx context.Context, projects ProjectReader, groupID, projectID string) error {
	if projectID == "" {
		return notMember{"an action on a project names it in project_id, one of this workspace's projects"}
	}
	stored, err := projects.GetByID(ctx, projectID)
	if errors.Is(err, project.ErrNotFound) {
		return notMember{fmt.Sprintf("there is no project %s", projectID)}
	} else if err != nil {
		return err
	}
	if stored.GroupID != groupID {
		return notMember{fmt.Sprintf("“%s” (%s) is not in this workspace", stored.Name, projectID)}
	}
	return nil
}

// Reaches answers why a chat that acts across projects does not reach
// projectID (ErrNotMember), or nil when it does: a workspace's chats reach
// its projects, and Mayka's own chat every project there is. Any other
// error means it could not be told now.
func Reaches(ctx context.Context, projects ProjectReader, scope, projectID string) error {
	if IsGroup(scope) {
		return Member(ctx, projects, scope, projectID)
	}
	if projectID == "" {
		return notMember{"an action on a project names it in project_id"}
	}
	if _, err := projects.GetByID(ctx, projectID); errors.Is(err, project.ErrNotFound) {
		return notMember{fmt.Sprintf("there is no project %s", projectID)}
	} else if err != nil {
		return err
	}
	return nil
}

// checkProject checks the project an action names against the chat it is
// proposed in, and answers why the chat cannot carry it; "" when it can. A
// project's own chat acts only on its project, so project_id names that
// project or none, and is cleared, as in a loose chat at the top level. In
// a chat that acts across projects (Across), an action on a project names
// one the chat reaches; one that needs none has it cleared. Work it follows
// in another project is checked too (checkAfter).
func (service *Service) checkProject(ctx context.Context, scope, chat string, action *featureartifact.AssistantAction) string {
	if why, err := WorkspaceScope(ctx, service.config.Projects, scope, action); why != "" {
		return why
	} else if err != nil {
		return "Commitarium could not check the projects it names now; propose it again in a moment"
	}
	if !Across(scope, chat) {
		if action.ProjectID != "" && action.ProjectID != scope {
			return "this chat acts only in its own project; leave project_id empty"
		}
		action.ProjectID = ""
		return service.checkAfter(ctx, scope, action)
	}
	may, needs := Carries(scope, *action)
	if !may {
		where := "your own chat"
		if IsGroup(scope) {
			where = "a workspace's"
		}
		return strings.ReplaceAll(string(action.Type), "_", " ") + " is done in a project's own chat, not " + where
	}
	// Research may name the project it is for, which then keeps what it
	// finds; anything else that needs no project names none.
	if !needs && (action.Type != featureartifact.AssistantResearch || action.ProjectID == "") {
		action.ProjectID = ""
		return ""
	}
	if err := Reaches(ctx, service.config.Projects, scope, action.ProjectID); err != nil {
		return err.Error()
	}
	return service.checkAfter(ctx, scope, action)
}

// projectOf is the project an action acts on: the one it names, from a chat
// that acts across projects, or else the chat's own scope. Only Mayka's own
// chat keeps a project_id at the top level (checkProject).
func projectOf(scope string, action featureartifact.AssistantAction) string {
	if (IsGroup(scope) || scope == TopLevel) && action.ProjectID != "" {
		return action.ProjectID
	}
	return scope
}

// groupTargets are the projects the waiting actions of a workspace's chats
// name, or of Mayka's own chat for the top level, for the watcher to look
// at each. A taken action whose project has left the workspace, or is gone,
// is left for the user, with why.
func (service *Service) groupTargets(ctx context.Context, group string) []string {
	chats := service.ownChats()
	if group != TopLevel {
		var err error
		if chats, err = service.chatsOf(group); err != nil {
			return nil
		}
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
			if err := Reaches(ctx, service.config.Projects, group, action.ProjectID); err != nil {
				if !errors.Is(err, ErrNotMember) {
					// Not known now: the next look tries again.
					log.Printf("does %s reach %s: %v", group, action.ProjectID, err)
					continue
				}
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
// workspace's chats and Mayka's own chat name it in among the other chats'
// (elsewhere), and the helpers they started for it (groupHelpers).
func (service *Service) readProject(ctx context.Context, scope string) (record, error) {
	stored, err := service.readEvery(scope)
	if err != nil {
		return record{}, err
	}
	if len(service.ownChats()) > 0 {
		if own, err := service.readChat(TopLevel, OwnChat); err == nil {
			for _, action := range own.Actions {
				if action.ProjectID == scope {
					stored.elsewhere = append(stored.elsewhere, action)
				}
			}
			for _, helper := range own.Helpers {
				if helper.ProjectID == scope {
					stored.groupHelpers = append(stored.groupHelpers, helper)
				}
			}
		}
	}
	if group := service.groupOf(ctx, scope); group != "" {
		if shared, err := service.readEvery(group); err == nil {
			for _, action := range shared.everyAction() {
				if action.ProjectID == scope {
					stored.elsewhere = append(stored.elsewhere, action)
				}
			}
			for _, helper := range shared.Helpers {
				if helper.ProjectID == scope {
					stored.groupHelpers = append(stored.groupHelpers, helper)
				}
			}
		}
	}
	return stored, nil
}

// lookActions are every action a look's scope owns: for a project, those of
// its own chats and those its workspace's chats name it in, as stored
// (readProject); otherwise those of stored's chats that mine accepts.
func (service *Service) lookActions(ctx context.Context, scope string, stored record, mine func(Action) bool) []Action {
	if inProject(scope) {
		if project, err := service.readProject(ctx, scope); err == nil {
			return project.everyAction()
		}
	}
	kept := make([]Action, 0)
	for _, action := range stored.everyAction() {
		if mine(action) {
			kept = append(kept, action)
		}
	}
	return kept
}

// siblingsOf are the projects a scope's turns read (workspace.Siblings): a
// workspace's chat reads all of its projects, a project's chat the others
// in its workspace, any other chat none.
func (service *Service) siblingsOf(ctx context.Context, scope string) ([]workspace.Sibling, error) {
	group, except := "", ""
	switch {
	case IsGroup(scope):
		group = scope
	case inProject(scope):
		stored, err := service.config.Projects.GetByID(ctx, scope)
		if err != nil {
			return nil, err
		}
		group, except = stored.GroupID, scope
	}
	if group == "" {
		return nil, nil
	}
	projects, err := service.config.Projects.List(ctx)
	if err != nil {
		return nil, err
	}
	return workspace.Siblings(projects, group, except), nil
}

// syncSiblings brings the turn's sibling checkouts up to date at its start,
// and answers those that are ready. A project moved out of the workspace
// is removed here. A sibling that cannot be read costs only itself.
func (service *Service) syncSiblings(ctx context.Context, scope, workspaceID string) []workspace.Sibling {
	if service.config.Siblings == nil {
		return nil
	}
	siblings, err := service.siblingsOf(ctx, scope)
	if err != nil {
		// Unknown now: keep what is there for the next turn to settle.
		log.Printf("sibling projects of %s: %v", scope, err)
		return nil
	}
	ready, err := service.config.Siblings.SyncSiblings(ctx, workspaceID, siblings)
	if err != nil {
		log.Printf("sibling checkouts of %s: %v", scope, err)
	}
	return ready
}

// dropSiblings removes a provider session's sibling checkouts once the chat
// has moved on from it, and what the coordinator kept for them.
func (service *Service) dropSiblings(ctx context.Context, workspaceID string) {
	if service.config.Siblings == nil {
		return
	}
	if _, err := service.config.Siblings.SyncSiblings(ctx, workspaceID, nil); err != nil {
		log.Printf("drop the sibling checkouts of %s: %v", workspaceID, err)
	}
}

// siblingsInstructions tell her where the turn's sibling checkouts are.
func siblingsInstructions(scope string, siblings []workspace.Sibling) string {
	if len(siblings) == 0 {
		return ""
	}
	var builder strings.Builder
	if IsGroup(scope) {
		builder.WriteString("\n\nRead-only checkouts of this workspace's projects' default branches, refreshed " +
			"at the start of each turn, are in your working directory:")
	} else {
		builder.WriteString("\n\nThis project is in a workspace. Read-only checkouts of its other projects' " +
			"default branches, refreshed at the start of each turn, are in your working directory:")
	}
	for _, sibling := range siblings {
		builder.WriteString(fmt.Sprintf("\n- %s/: %s (%s)%s", sibling.Path(), sibling.ProjectName, sibling.ProjectID, sibling.Reached()))
	}
	if workspace.AnyHost(siblings) {
		builder.WriteString(workspace.ReachNote)
	}
	builder.WriteString("\nRead them to answer how the projects fit together; they are references only, never " +
		"edited there. The published OpenAPI contract stays the stable interface between the projects: work " +
		"orders rely on it over another project's internals.")
	return builder.String()
}

// WorkspaceScope checks a workspace card, or a new app or project, against
// the chat it is proposed in (WORKSPACE_ACTIONS_PLAN.md), filling what the
// chat implies: a project's chat moves itself, and a workspace's chat
// deletes itself. It answers why the chat cannot carry it, "" when it can,
// and leaves other actions alone. Any other error means it could not be
// told now.
func WorkspaceScope(ctx context.Context, projects ProjectReader, scope string, action *featureartifact.AssistantAction) (string, error) {
	switch action.Type {
	case featureartifact.AssistantCreateApp, featureartifact.AssistantPlanProject:
		if !inProject(scope) {
			return "", nil
		}
		// A project's chat adds a sibling only to the workspace it is in.
		own, err := projects.GetByID(ctx, scope)
		if err != nil {
			return "", err
		}
		if own.GroupID == "" {
			return "a new app or project is made at the top level, or from a project's chat once the project is in a workspace", nil
		}
		return "", nil
	case featureartifact.AssistantCreateWorkspace:
		if IsGroup(scope) {
			return "workspaces do not nest: create one from the top level or a project's chat", nil
		}
		if inProject(scope) && !slices.Contains(action.ProjectIDs, scope) {
			action.ProjectIDs = append([]string{scope}, action.ProjectIDs...)
		}
		if len(action.ProjectIDs) > featureartifact.MaxWorkspaceProjects {
			return fmt.Sprintf("a workspace card moves at most %d projects", featureartifact.MaxWorkspaceProjects), nil
		}
		return projectsExist(ctx, projects, action.ProjectIDs)
	case featureartifact.AssistantMoveProject:
		switch {
		case inProject(scope):
			if len(action.ProjectIDs) == 0 {
				action.ProjectIDs = []string{scope}
			}
			if len(action.ProjectIDs) != 1 || action.ProjectIDs[0] != scope {
				return "this chat moves only its own project; leave project_ids empty", nil
			}
		case IsGroup(scope):
			if action.WorkspaceID != "" && action.WorkspaceID != scope {
				return "this chat moves projects into this workspace or out of it", nil
			}
		}
		if len(action.ProjectIDs) == 0 {
			return "move_project names the projects to move in project_ids", nil
		}
		if why, err := projectsExist(ctx, projects, action.ProjectIDs); why != "" || err != nil {
			return why, err
		}
		if IsGroup(scope) {
			for _, id := range action.ProjectIDs {
				stored, err := projects.GetByID(ctx, id)
				if err != nil {
					return "", err
				}
				if action.WorkspaceID == "" && stored.GroupID != scope {
					return fmt.Sprintf("“%s” is not in this workspace, so it cannot move out of it", stored.Name), nil
				}
				if action.WorkspaceID == scope && stored.GroupID == scope {
					return fmt.Sprintf("“%s” is already in this workspace", stored.Name), nil
				}
			}
		}
		return "", nil
	case featureartifact.AssistantDeleteWorkspace:
		switch {
		case inProject(scope):
			return "a workspace is deleted from the top level or its own chat", nil
		case IsGroup(scope):
			if action.WorkspaceID == "" {
				action.WorkspaceID = scope
			}
			if action.WorkspaceID != scope {
				return "this chat deletes only its own workspace", nil
			}
		case action.WorkspaceID == "":
			return "delete_workspace names the workspace in workspace_id", nil
		}
		return "", nil
	}
	return "", nil
}

// projectsExist answers which of ids names no project.
func projectsExist(ctx context.Context, projects ProjectReader, ids []string) (string, error) {
	for _, id := range ids {
		if _, err := projects.GetByID(ctx, id); errors.Is(err, project.ErrNotFound) {
			return fmt.Sprintf("there is no project %s", id), nil
		} else if err != nil {
			return "", err
		}
	}
	return "", nil
}
