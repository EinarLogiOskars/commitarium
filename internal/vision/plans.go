package vision

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/featureartifact"
)

// Plans (ADR-043): a plan is something Mayka writes and the project keeps,
// like a work order. There is no planning mode and no open plan: she talks
// the work through with the user in an ordinary chat and, once she has what
// she needs, writes the whole plan in one step. A project holds any number
// of plans, built or not. A plan that is not built keeps its slices to
// itself and changes nothing else in the project; Build it turns them into
// vision items, after what the vision already has.

type PlanStatus string

const (
	PlanNotStarted PlanStatus = "not_started"
	// PlanBuilt is a plan whose slices are vision items. Whether they are
	// all delivered is read from those items.
	PlanBuilt PlanStatus = "built"
)

var (
	ErrPlanNotFound = errors.New("the project has no such plan")
	// ErrPlanBuilt is returned for a change to a plan that was built: it
	// stays as the record of what was built.
	ErrPlanBuilt = errors.New("the plan is already built")
)

// PlanRecord is a plan the project keeps: what it is for, the written
// document, and its slices.
type PlanRecord struct {
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Status PlanStatus `json:"status"`
	// Stale says work has merged in the project since the plan was last
	// written, so it is checked against the code before it is built. It is
	// set for whoever reads the plan (MarkStale), never stored.
	Stale bool   `json:"stale"`
	Goal  string `json:"goal"`
	// Document is the written plan, in markdown: the goal, decisions with
	// their reasons, design notes, and the slices as a numbered checklist.
	// DocumentPath is where in the repository its first slice commits it,
	// such as docs/plans/sharing.md; set when the plan is first written, it
	// stays.
	Document     string                       `json:"document,omitempty"`
	DocumentPath string                       `json:"document_path,omitempty"`
	Decisions    []string                     `json:"decisions"`
	Questions    []string                     `json:"open_questions"`
	Stack        *featureartifact.VisionStack `json:"stack,omitempty"`
	// Items are the plan's slices as it was written: the build items, which
	// are vision items only once the plan is built.
	Items []featureartifact.PlanItem `json:"items"`
	// Uses names the research and the helper files (mockups, reports) the
	// plan was written from. They are the project's, not the plan's.
	Uses []string `json:"uses"`
	// Slices are the IDs of the vision items the plan became when it was
	// built, top level and sub-items alike.
	Slices    []string   `json:"slices"`
	WrittenAt time.Time  `json:"written_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	BuiltAt   *time.Time `json:"built_at,omitempty"`
}

// Built reports whether the plan was built.
func (plan PlanRecord) Built() bool { return plan.Status == PlanBuilt }

// ResearchNote is what a research helper found, with its sources.
type ResearchNote struct {
	Title    string    `json:"title"`
	Findings string    `json:"findings"`
	Sources  []string  `json:"sources"`
	AddedAt  time.Time `json:"added_at"`
}

// PlanDraft is a plan as Mayka writes it: a new one, or with ID the
// revision of one that is not built. In a revision an empty Title, Goal or
// Document, a nil Stack and no Items keep what the plan has; Decisions,
// Questions and Uses replace its lists.
type PlanDraft struct {
	ID        string                       `json:"id,omitempty"`
	Title     string                       `json:"title"`
	Goal      string                       `json:"goal"`
	Document  string                       `json:"document"`
	Decisions []string                     `json:"decisions"`
	Questions []string                     `json:"open_questions"`
	Stack     *featureartifact.VisionStack `json:"stack,omitempty"`
	Items     []featureartifact.PlanItem   `json:"items"`
	Uses      []string                     `json:"uses"`
}

// Kept is what a project keeps of its planning, whether or not it has a
// vision: its plans, oldest first, and the research done in it.
type Kept struct {
	Plans    []PlanRecord   `json:"plans"`
	Research []ResearchNote `json:"research"`
}

// InitialPlanTitle names a project's first plan.
const InitialPlanTitle = "Initial plan"

const (
	maxUnbuiltPlans  = 20
	maxResearchNotes = 30
	maxFindingsBytes = 16 * 1024
	maxSources       = 20
)

// Begin gives a new project its vision before anything is planned: goal as
// its statement, and no items. began is false for a project that has a
// vision, which stays as it is.
func (service *Service) Begin(ctx context.Context, projectID, goal string) (stored Vision, began bool, err error) {
	// Reading first seeds a vision the repository carries.
	if current, err := service.Get(ctx, projectID); err == nil {
		return current, false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Vision{}, false, err
	}
	if goal = strings.TrimSpace(goal); goal == "" {
		return Vision{}, false, fmt.Errorf("%w: say what the project is for", ErrInvalid)
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	current, err := service.record(projectID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Vision{}, false, err
	}
	if current.written() {
		return current, false, nil
	}
	stored, err = service.write(Vision{
		ProjectID: projectID, Source: "user", Revision: current.Revision + 1, Plans: current.Plans, Research: current.Research,
		Plan: featureartifact.VisionPlan{
			Statement: goal, Confidence: "medium", Priorities: []featureartifact.VisionPriority{}, Guesses: []string{},
		},
	})
	return stored, err == nil, err
}

// Kept returns the project's plans and research. A project without a
// vision may have both.
func (service *Service) Kept(ctx context.Context, projectID string) (Kept, error) {
	if _, err := service.projects.GetByID(ctx, projectID); err != nil {
		return Kept{}, err
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	current, err := service.record(projectID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Kept{}, err
	}
	return Kept{Plans: append([]PlanRecord{}, current.Plans...), Research: append([]ResearchNote{}, current.Research...)}, nil
}

// WritePlan keeps the plan Mayka wrote: a new one, or the revision of the
// one draft names. Nothing else in the project changes: the vision's items
// are untouched until the plan is built.
func (service *Service) WritePlan(ctx context.Context, projectID string, draft PlanDraft) (PlanRecord, error) {
	if _, err := service.projects.GetByID(ctx, projectID); err != nil {
		return PlanRecord{}, err
	}
	title, goal := strings.Join(strings.Fields(draft.Title), " "), strings.TrimSpace(draft.Goal)
	document := strings.TrimSpace(draft.Document)
	decisions, questions, uses := trimmed(draft.Decisions), trimmed(draft.Questions), trimmed(draft.Uses)
	switch {
	case len(document) > featureartifact.MaxPlanDocumentBytes:
		return PlanRecord{}, fmt.Errorf("%w: the written plan is too long", ErrInvalid)
	case len(title) > featureartifact.MaxStepTextBytes || len(goal) > featureartifact.MaxGoalBytes:
		return PlanRecord{}, fmt.Errorf("%w: the plan's title or goal is too long", ErrInvalid)
	case len(decisions) > featureartifact.MaxPlanDecisions || len(questions) > featureartifact.MaxPlanQuestions ||
		len(uses) > featureartifact.MaxPlanUses:
		return PlanRecord{}, fmt.Errorf("%w: at most %d decisions, %d open questions and %d things used",
			ErrInvalid, featureartifact.MaxPlanDecisions, featureartifact.MaxPlanQuestions, featureartifact.MaxPlanUses)
	}
	for _, text := range slices.Concat(decisions, questions, uses) {
		if len(text) > featureartifact.MaxStepTextBytes {
			return PlanRecord{}, fmt.Errorf("%w: a decision, question or thing used is too long", ErrInvalid)
		}
	}
	stack := knownStack(draft.Stack)
	if draft.Stack != nil && stack == nil {
		return PlanRecord{}, fmt.Errorf("%w: the stack names none of these runtime presets: %s", ErrInvalid, presetList())
	}
	// The slices must be able to become vision items.
	if _, _, err := addSlices(featureartifact.VisionPlan{}, draft.Items, 0, ""); err != nil {
		return PlanRecord{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	current, err := service.record(projectID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return PlanRecord{}, err
	}
	current.ProjectID = projectID
	now := service.now()
	plan := PlanRecord{Status: PlanNotStarted, Slices: []string{}, WrittenAt: now}
	at := len(current.Plans)
	if draft.ID == "" {
		if document == "" || len(draft.Items) == 0 {
			return PlanRecord{}, fmt.Errorf("%w: a plan needs its written document and its slices", ErrInvalid)
		}
		unbuilt := 0
		for _, kept := range current.Plans {
			if !kept.Built() {
				unbuilt++
			}
		}
		if unbuilt >= maxUnbuiltPlans {
			return PlanRecord{}, fmt.Errorf("%w: the project keeps at most %d plans that are not built", ErrInvalid, maxUnbuiltPlans)
		}
		if plan.ID, err = newPlanID(current.Plans); err != nil {
			return PlanRecord{}, err
		}
		current.Plans = append(append([]PlanRecord{}, current.Plans...), plan)
	} else {
		if at = planIndex(current.Plans, draft.ID); at < 0 {
			return PlanRecord{}, ErrPlanNotFound
		}
		if plan = current.Plans[at]; plan.Built() {
			return PlanRecord{}, ErrPlanBuilt
		}
		current.Plans = append([]PlanRecord{}, current.Plans...)
	}
	if document != "" {
		plan.Document = document
	}
	if title != "" {
		plan.Title = title
	}
	if plan.Title == "" {
		plan.Title = headingOf(plan.Document, "Plan")
	}
	if plan.DocumentPath == "" {
		plan.DocumentPath = documentPath(plan.Title, current)
	}
	if goal != "" {
		plan.Goal = goal
	}
	if stack != nil {
		plan.Stack = stack
	}
	if len(draft.Items) > 0 {
		plan.Items = draft.Items
	}
	plan.Decisions, plan.Questions, plan.Uses, plan.UpdatedAt = decisions, questions, uses, now
	current.Plans[at] = plan
	if _, err := service.write(current); err != nil {
		return PlanRecord{}, err
	}
	return plan, nil
}

// BuildPlan is the decision to build a plan: its slices become vision
// items, in priorities of their own after those of the vision that still
// have work to do (delivered says which work orders have merged; nil knows
// of none), each naming the written plan it is a slice of, and the plan is
// built. A
// project's first plan also sets what the vision says of the whole project:
// its statement, and what is still open as its guesses.
func (service *Service) BuildPlan(ctx context.Context, projectID, planID string, delivered func(workOrderID string) bool) (Vision, error) {
	if _, err := service.projects.GetByID(ctx, projectID); err != nil {
		return Vision{}, err
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	current, err := service.record(projectID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Vision{}, err
	}
	at := planIndex(current.Plans, planID)
	if at < 0 {
		return Vision{}, ErrPlanNotFound
	}
	plan := current.Plans[at]
	if plan.Built() {
		return Vision{}, ErrPlanBuilt
	}
	vision := current.Plan
	if !hasItems(vision) {
		if plan.Goal != "" || vision.Statement == "" {
			vision.Statement = cmp.Or(plan.Goal, plan.Title)
		}
		vision.Confidence, vision.Guesses = "high", []string{}
		if len(plan.Questions) > 0 {
			vision.Confidence = "medium"
			vision.Guesses = plan.Questions[:min(len(plan.Questions), featureartifact.MaxBriefItems)]
		}
	}
	if plan.Stack != nil {
		vision.Stack = plan.Stack
	}
	vision, plan.Slices, err = addSlices(vision, plan.Items, nextPriority(vision, delivered), plan.DocumentPath)
	if err != nil {
		return Vision{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	now := service.now()
	plan.Status, plan.BuiltAt = PlanBuilt, &now
	current.Plans = append([]PlanRecord{}, current.Plans...)
	current.Plans[at] = plan
	current.Plan, current.Source = vision, "assistant"
	current.Revision++
	return service.write(current)
}

// DeletePlan drops a plan that is not built. Only the plan goes: the
// research and files it used are the project's.
func (service *Service) DeletePlan(ctx context.Context, projectID, planID string) error {
	if _, err := service.projects.GetByID(ctx, projectID); err != nil {
		return err
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	current, err := service.record(projectID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	at := planIndex(current.Plans, planID)
	if at < 0 {
		return ErrPlanNotFound
	}
	if current.Plans[at].Built() {
		return ErrPlanBuilt
	}
	current.Plans = slices.Delete(append([]PlanRecord{}, current.Plans...), at, at+1)
	_, err = service.write(current)
	return err
}

// AddResearch keeps what a research helper found in the project, with the
// sources its findings name, whatever the research was for: a plan may name
// it, and it outlives any plan.
func (service *Service) AddResearch(ctx context.Context, projectID, title, findings string) error {
	if _, err := service.projects.GetByID(ctx, projectID); err != nil {
		return err
	}
	title, findings = strings.TrimSpace(title), strings.TrimSpace(findings)
	if title == "" || findings == "" {
		return ErrInvalid
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	current, err := service.record(projectID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	current.ProjectID = projectID
	sources := Sources(findings)
	if len(findings) > maxFindingsBytes {
		findings = strings.ToValidUTF8(findings[:maxFindingsBytes], "") + "…"
	}
	current.Research = append(append([]ResearchNote{}, current.Research...),
		ResearchNote{Title: title, Findings: findings, Sources: sources, AddedAt: service.now()})
	if len(current.Research) > maxResearchNotes {
		current.Research = current.Research[len(current.Research)-maxResearchNotes:]
	}
	_, err = service.write(current)
	return err
}

// MarkStale sets Stale on the plans that are not built and were last
// written before merged, when work last merged in their project.
func MarkStale(plans []PlanRecord, merged time.Time) {
	for index := range plans {
		plans[index].Stale = !plans[index].Built() && merged.After(plans[index].UpdatedAt)
	}
}

// addSlices adds a plan's items to the vision's plan as its slices: an
// item's own priority counts from base, so the plan's first items land at
// base and what it says can wait after it. path, when set, is the written
// plan they are slices of. It answers the IDs of the items it added, top
// level and sub-items alike.
func addSlices(
	plan featureartifact.VisionPlan, items []featureartifact.PlanItem, base int, path string,
) (featureartifact.VisionPlan, []string, error) {
	ids := []string{}
	for _, item := range items {
		// P9 is the last priority there is.
		level := min(base+max(item.Priority, 0), 9)
		var id string
		var err error
		if plan, id, err = addSlice(plan, level, item, path); err != nil {
			return featureartifact.VisionPlan{}, nil, err
		}
		added, _, _ := Find(plan, id)
		ids = append(ids, added.ID)
		for _, sub := range added.Items {
			ids = append(ids, sub.ID)
		}
	}
	return plan, ids, nil
}

// addSlice adds one item. The plan it is added to need not be a whole
// vision yet, so only what is added is checked.
func addSlice(
	plan featureartifact.VisionPlan, level int, item featureartifact.PlanItem, path string,
) (featureartifact.VisionPlan, string, error) {
	whole := plan
	if whole.Statement == "" {
		whole.Statement, whole.Confidence = "-", "medium"
	}
	whole, id, err := whole.AddPlannedItem(level, item, path)
	if err != nil {
		return featureartifact.VisionPlan{}, "", err
	}
	plan.Priorities = whole.Priorities
	return plan, id, nil
}

// nextPriority is where the next plan's slices go: the priority after the
// highest one that still has an item to deliver, and P0 where every item is
// delivered or there is none. Priorities whose work is done are used again,
// so plans built one after another do not pile up in the last one.
func nextPriority(plan featureartifact.VisionPlan, delivered func(workOrderID string) bool) int {
	next := 0
	for _, priority := range plan.Priorities {
		if !allDelivered(priority.Items, delivered) {
			next = max(next, priority.Level+1)
		}
	}
	return min(next, 9) // P9 is the last priority there is
}

// allDelivered reports whether every item is delivered: marked done, or
// with a work order that has merged; a group, when all its sub-items are.
func allDelivered(items []featureartifact.VisionItem, delivered func(workOrderID string) bool) bool {
	for _, item := range items {
		switch {
		case len(item.Items) > 0:
			if !allDelivered(item.Items, delivered) {
				return false
			}
		case item.Done || (item.FeatureID != "" && delivered != nil && delivered(item.FeatureID)):
		default:
			return false
		}
	}
	return true
}

func hasItems(plan featureartifact.VisionPlan) bool {
	for _, priority := range plan.Priorities {
		if len(priority.Items) > 0 {
			return true
		}
	}
	return false
}

func planIndex(plans []PlanRecord, id string) int {
	return slices.IndexFunc(plans, func(plan PlanRecord) bool { return plan.ID == id })
}

// newPlanID is a short ID no plan of the project has. It is random rather
// than counted, so a card for a deleted plan never builds a later one.
func newPlanID(plans []PlanRecord) (string, error) {
	for {
		random := make([]byte, 3)
		if _, err := rand.Read(random); err != nil {
			return "", ErrUnavailable
		}
		if id := "plan-" + hex.EncodeToString(random); planIndex(plans, id) < 0 {
			return id, nil
		}
	}
}

// headingOf is a document's first heading, or fallback without one.
func headingOf(document, fallback string) string {
	for _, line := range strings.Split(document, "\n") {
		if heading, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok && strings.TrimSpace(heading) != "" {
			return strings.TrimSpace(heading)
		}
	}
	return fallback
}

func trimmed(values []string) []string {
	kept := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			kept = append(kept, value)
		}
	}
	return kept
}

var urlPattern = regexp.MustCompile(`https?://[^\s)\]>"']+`)

// Sources are the URLs research findings name, those after its closing
// "Sources:" when it has one.
func Sources(findings string) []string {
	if index := strings.LastIndex(strings.ToLower(findings), "sources:"); index >= 0 {
		findings = findings[index:]
	}
	seen, sources := map[string]bool{}, []string{}
	for _, found := range urlPattern.FindAllString(findings, -1) {
		found = strings.TrimRight(found, ".,;:")
		if !seen[found] && len(sources) < maxSources {
			seen[found] = true
			sources = append(sources, found)
		}
	}
	return sources
}
