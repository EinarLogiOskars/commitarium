package featureartifact

import (
	"fmt"
	"sort"
	"strings"
)

// VisionPlan is a project's vision (ADR-020): why it exists and what it should
// become, and the prioritized work that gets it there. Priorities run from P0
// (needed first); items nest up to three levels, and only items without
// children become work orders.
type VisionPlan struct {
	Statement  string           `json:"statement"`
	Priorities []VisionPriority `json:"priorities"`
	// Confidence is how sure the assistant is that it had what it needed:
	// high, medium, or low. Guesses name what it had to assume.
	Confidence string   `json:"confidence"`
	Guesses    []string `json:"guesses"`
	// Stack is the assistant's recommendation for a project that has no code
	// yet: the runtime presets to install and the frameworks to scaffold.
	Stack *VisionStack `json:"stack,omitempty"`
	// Design is the app's design brief in markdown, for an app with a
	// screen: the direction its look follows. The project's setup writes it
	// to DesignBriefPath, which is the copy agents read and keep true.
	Design string `json:"design,omitempty"`
}

// DesignBriefPath is where a project keeps its design brief.
const DesignBriefPath = "docs/DESIGN.md"

// MaxDesignBytes bounds a design brief.
const MaxDesignBytes = 16 * 1024

// DesignBrief is what an app's design brief holds, for whoever writes one.
const DesignBrief = "the direction in a few sentences (what the app should feel like, and why that fits " +
	"what it is for and who uses it), so it has a character of its own instead of a generic look; " +
	WhereUsed + "; the " +
	"palette, for light and dark; type; density and spacing; the key interactions; the component library " +
	"and the icon set it is built with, chosen from the well-known ones to fit the stack and the direction " +
	"(outline icons, never emoji); where it is used on a phone, the device's safe areas respected and controls within a " +
	"thumb's reach; the pitfalls to avoid; and last \"What we learned\": what apps of its kind do well and " +
	"what their users complain about, with the sources, when research found any"

// WhereUsed is the part of a design brief that says which screens the app
// is for. Builders lay it out for them and the checks of its look open it
// at them (APP_DESIGN_PLAN.md, Part B.9).
const WhereUsed = "where it is used: on a phone, on a computer, or both, which is the answer when " +
	"nothing says otherwise, and which parts are mainly for which when they differ (logging on the phone, " +
	"reports at a desk), with a tablet or another screen only once the user has named it"

// WidePlan is how a build plan orders its items so most of them can be
// built at the same time (ADR-037): the shared foundation first, then
// features that need only the foundation.
const WidePlan = "Order the plan so most of it can be built at the same time. Make the first item the " +
	"shared foundation the features build on: for an app with a screen its look (the design system its " +
	"design brief describes: colours, type, and the shared parts every screen uses, shown on the main page), " +
	"the app's structure and navigation, its routes, the data types " +
	"and API shapes the features share, and the main page with a clear place for each feature, without the " +
	"features themselves. Then plan each feature so it needs only the foundation: filters, refreshing, and " +
	"keyboard shortcuts each add to the page the foundation made, so none of them waits on another. An item " +
	"needs another only when it truly uses that one's behaviour (not when it only touches the same page); " +
	"then end its description with \"Needs: <that item's title>.\""

type VisionStack struct {
	Presets    []string `json:"presets"`
	Frameworks string   `json:"frameworks"`
	Reason     string   `json:"reason"`
}

const maxVisionStackPresets = 4

type VisionPriority struct {
	Level int          `json:"level"`
	Items []VisionItem `json:"items"`
}

type VisionItem struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Items       []VisionItem `json:"items,omitempty"`
	// FeatureID is the work order delivering a leaf item.
	FeatureID string `json:"feature_id,omitempty"`
	// Document is the repository path of the written plan the item is a
	// slice of (PLAN_MODE_PLAN.md PM6), such as docs/plans/sharing.md; its
	// work order commits or reads it there.
	Document string `json:"document,omitempty"`
	// Done marks a leaf item the project already delivers without a work
	// order, such as one the code did before the vision was written.
	Done bool `json:"done,omitempty"`
}

const (
	MaxVisionDepth    = 3
	MaxVisionItems    = 200
	maxVisionPriority = 9
)

// Validate checks a vision plan's shape. Item IDs must be unique.
func (plan VisionPlan) Validate() error {
	if err := validRequiredText("vision statement", plan.Statement, MaxGoalBytes); err != nil {
		return err
	}
	if len(plan.Design) > MaxDesignBytes {
		return fmt.Errorf("%w: the design brief is too long", ErrInvalidArtifact)
	}
	switch plan.Confidence {
	case "high", "medium", "low":
	default:
		return fmt.Errorf("%w: vision confidence must be high, medium, or low", ErrInvalidArtifact)
	}
	if len(plan.Guesses) > MaxBriefItems {
		return fmt.Errorf("%w: too many vision guesses", ErrInvalidArtifact)
	}
	for index, guess := range plan.Guesses {
		if err := validRequiredText(fmt.Sprintf("vision guess %d", index+1), guess, MaxStepTextBytes); err != nil {
			return err
		}
	}
	if plan.Stack != nil {
		if len(plan.Stack.Presets) == 0 || len(plan.Stack.Presets) > maxVisionStackPresets {
			return fmt.Errorf("%w: a recommended stack names one to %d presets", ErrInvalidArtifact, maxVisionStackPresets)
		}
		for _, preset := range plan.Stack.Presets {
			if !stepIDPattern.MatchString(preset) {
				return fmt.Errorf("%w: stack preset %q is invalid", ErrInvalidArtifact, preset)
			}
		}
		if len(plan.Stack.Frameworks) > MaxStepTextBytes || len(plan.Stack.Reason) > MaxStepTextBytes {
			return fmt.Errorf("%w: the recommended stack is too long", ErrInvalidArtifact)
		}
	}
	seenLevels := map[int]bool{}
	seenItems := map[string]bool{}
	count := 0
	for _, priority := range plan.Priorities {
		if priority.Level < 0 || priority.Level > maxVisionPriority || seenLevels[priority.Level] {
			return fmt.Errorf("%w: vision priorities must be distinct levels from P0 to P%d", ErrInvalidArtifact, maxVisionPriority)
		}
		seenLevels[priority.Level] = true
		if err := validateVisionItems(priority.Items, 1, seenItems, &count); err != nil {
			return err
		}
	}
	return nil
}

func validateVisionItems(items []VisionItem, depth int, seen map[string]bool, count *int) error {
	if len(items) > 0 && depth > MaxVisionDepth {
		return fmt.Errorf("%w: vision items nest at most %d levels", ErrInvalidArtifact, MaxVisionDepth)
	}
	for _, item := range items {
		*count++
		if *count > MaxVisionItems {
			return fmt.Errorf("%w: a vision holds at most %d items", ErrInvalidArtifact, MaxVisionItems)
		}
		if !stepIDPattern.MatchString(item.ID) || seen[item.ID] {
			return fmt.Errorf("%w: vision item %q has an invalid or repeated ID", ErrInvalidArtifact, item.ID)
		}
		seen[item.ID] = true
		if err := validRequiredText("vision item "+item.ID+" title", item.Title, MaxStepTextBytes); err != nil {
			return err
		}
		if item.Description != strings.TrimSpace(item.Description) || len(item.Description) > MaxStepTextBytes {
			return fmt.Errorf("%w: vision item %q description is invalid", ErrInvalidArtifact, item.ID)
		}
		if len(item.Document) > MaxPlanDocumentPathBytes {
			return fmt.Errorf("%w: vision item %q names too long a plan document", ErrInvalidArtifact, item.ID)
		}
		if len(item.Items) > 0 && (item.FeatureID != "" || item.Done) {
			return fmt.Errorf("%w: vision item %q groups others, so it has no work order and is done when they are", ErrInvalidArtifact, item.ID)
		}
		if err := validateVisionItems(item.Items, depth+1, seen, count); err != nil {
			return err
		}
	}
	return nil
}

// NormalizeProposed trims a proposed plan and gives its items stable IDs
// derived from their titles; proposed items have no work orders yet.
func (plan VisionPlan) NormalizeProposed() (VisionPlan, error) {
	plan.Statement = strings.TrimSpace(plan.Statement)
	plan.Design = strings.TrimSpace(plan.Design)
	plan.Confidence = strings.ToLower(strings.TrimSpace(plan.Confidence))
	plan.Guesses = trimmedVisionTexts(plan.Guesses)
	if plan.Stack != nil {
		presets := trimmedVisionTexts(plan.Stack.Presets)
		if len(presets) == 0 {
			plan.Stack = nil
		} else {
			plan.Stack = &VisionStack{
				Presets: presets, Frameworks: strings.TrimSpace(plan.Stack.Frameworks),
				Reason: strings.TrimSpace(plan.Stack.Reason),
			}
		}
	}
	seen := map[string]bool{}
	for index := range plan.Priorities {
		plan.Priorities[index].Items = normalizeVisionItems(plan.Priorities[index].Items, seen)
	}
	return plan, plan.Validate()
}

func normalizeVisionItems(items []VisionItem, seen map[string]bool) []VisionItem {
	normalized := make([]VisionItem, 0, len(items))
	for _, item := range items {
		item.Title = strings.TrimSpace(item.Title)
		item.Description = strings.TrimSpace(item.Description)
		item.FeatureID = ""
		if len(item.Items) > 0 {
			item.Done = false
		}
		base := normalizeIDs([]string{item.Title}, "item")[0]
		id, suffix := base, 2
		for seen[id] {
			id = fmt.Sprintf("%s-%d", base, suffix)
			suffix++
		}
		seen[id] = true
		item.ID = id
		item.Items = normalizeVisionItems(item.Items, seen)
		normalized = append(normalized, item)
	}
	return normalized
}

func trimmedVisionTexts(values []string) []string {
	trimmed := make([]string, 0, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			trimmed = append(trimmed, value)
		}
	}
	return trimmed
}

// AddItem appends a top-level item to a priority, creating the priority when
// the plan has none at that level, and returns the item's new ID. A work
// order can be linked to it at once, as when work done outside the plan
// joins it.
func (plan VisionPlan) AddItem(level int, title, description, featureID string) (VisionPlan, string, error) {
	return plan.addItem(level, VisionItem{
		Title: strings.TrimSpace(title), Description: strings.TrimSpace(description), FeatureID: strings.TrimSpace(featureID),
	}, nil)
}

// AddPlannedItem adds a build plan's item at level, with its sub-items,
// as AddItem does; document, when set, is the written plan the item and its
// sub-items are slices of.
func (plan VisionPlan) AddPlannedItem(level int, planned PlanItem, document string) (VisionPlan, string, error) {
	item := VisionItem{
		Title: strings.TrimSpace(planned.Title), Description: strings.TrimSpace(planned.Description), Document: document,
	}
	return plan.addItem(level, item, planned.Items)
}

func (plan VisionPlan) addItem(level int, item VisionItem, subItems []PlanSubItem) (VisionPlan, string, error) {
	if level < 0 || level > maxVisionPriority {
		return VisionPlan{}, "", fmt.Errorf("%w: priorities run from P0 to P%d", ErrInvalidArtifact, maxVisionPriority)
	}
	seen := map[string]bool{}
	var collect func([]VisionItem)
	collect = func(items []VisionItem) {
		for _, item := range items {
			seen[item.ID] = true
			collect(item.Items)
		}
	}
	for _, priority := range plan.Priorities {
		collect(priority.Items)
	}
	uniqueID := func(title string) string {
		base := normalizeIDs([]string{title}, "item")[0]
		id, suffix := base, 2
		for seen[id] {
			id = fmt.Sprintf("%s-%d", base, suffix)
			suffix++
		}
		seen[id] = true
		return id
	}
	item.ID = uniqueID(item.Title)
	for _, sub := range subItems {
		title := strings.TrimSpace(sub.Title)
		item.Items = append(item.Items, VisionItem{
			ID: uniqueID(title), Title: title, Description: strings.TrimSpace(sub.Description), Document: item.Document,
		})
	}
	id := item.ID
	priorities := make([]VisionPriority, 0, len(plan.Priorities)+1)
	added := false
	for _, priority := range plan.Priorities {
		if priority.Level == level {
			priority.Items = append(append([]VisionItem(nil), priority.Items...), item)
			added = true
		}
		priorities = append(priorities, priority)
	}
	if !added {
		priorities = append(priorities, VisionPriority{Level: level, Items: []VisionItem{item}})
		sort.Slice(priorities, func(i, j int) bool { return priorities[i].Level < priorities[j].Level })
	}
	plan.Priorities = priorities
	if err := plan.Validate(); err != nil {
		return VisionPlan{}, "", err
	}
	return plan, id, nil
}
