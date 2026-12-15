package httpapi

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/EinarLogiOskars/commitarium/internal/conversations"
)

// applyLinkWorkOrders records what existing work orders build on, for work
// made before builds_on was kept (TECH_TREE_PLAN.md): the Work graph then
// draws the project as a tree. An entry names a work order of the same
// project by ID or exact title and is stored as its ID; one that names none,
// or the work order itself, is left out.
func (api *API) applyLinkWorkOrders(
	w http.ResponseWriter, r *http.Request, projectID string, action conversations.Action,
) (string, bool) {
	if api.buildsOn == nil || api.features == nil {
		writeError(w, http.StatusServiceUnavailable, "builds_on_unavailable", "what work builds on cannot be recorded here")
		return "", false
	}
	features, err := api.features.List(r.Context(), projectID)
	if err != nil {
		writeConversationError(w, err)
		return "", false
	}
	byID, byTitle := map[string]bool{}, map[string]string{}
	for _, item := range features {
		byID[item.ID] = true
		title := strings.ToLower(strings.TrimSpace(item.Title))
		if _, taken := byTitle[title]; !taken {
			byTitle[title] = item.ID
		}
	}
	resolve := func(entry string) string {
		entry = strings.TrimSpace(entry)
		if byID[entry] {
			return entry
		}
		return byTitle[strings.ToLower(strings.TrimSpace(entry))]
	}
	if len(action.Links) > 100 {
		writeError(w, http.StatusBadRequest, "invalid_action", "link_work_orders names at most 100 work orders")
		return "", false
	}
	linked, unknown := 0, 0
	for _, link := range action.Links {
		id := resolve(link.WorkOrderID)
		if id == "" {
			unknown++
			continue
		}
		entries := []string{}
		for _, entry := range link.BuildsOn {
			if target := resolve(entry); target != "" && target != id && !slices.Contains(entries, target) {
				entries = append(entries, target)
			}
		}
		if err := api.buildsOn.SetBuildsOn(r.Context(), id, entries); err != nil {
			writeConversationError(w, err)
			return "", false
		}
		linked++
	}
	if linked == 0 {
		writeError(w, http.StatusBadRequest, "work_order_not_found", "none of the work orders is in this project")
		return "", false
	}
	result := fmt.Sprintf("Recorded what %d work orders build on; the Work graph draws them as a tree.", linked)
	if linked == 1 {
		result = "Recorded what 1 work order builds on; the Work graph draws it under that work."
	}
	if unknown > 0 {
		result += fmt.Sprintf(" Left out %d that named no work order here.", unknown)
	}
	return result, true
}
