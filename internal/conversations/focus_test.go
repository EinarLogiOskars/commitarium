package conversations

import (
	"errors"
	"strings"
	"testing"

	"github.com/EinarLogiOskars/commitarium/internal/feature"
	"github.com/EinarLogiOskars/commitarium/internal/project"
)

// Opened on a Draft, the assistant hears which work order the user means
// and how to clarify it; the chip names it until the user clears it.
func TestTheFocusTellsTheAssistantWhatTheUserMeans(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Features = &featuresStub{features: []feature.Feature{
		{ID: "fea_sort", Title: "Sort the shelf", Description: "By date.", State: feature.StateDraft},
	}}
	if _, err := service.SetFocus(t.Context(), "prj_test", &Focus{Kind: FocusWorkOrder, WorkOrderID: "fea_missing"}); err == nil {
		t.Fatal("focused on a work order that does not exist")
	}
	conversation, err := service.SetFocus(t.Context(), "prj_test", &Focus{Kind: FocusWorkOrder, WorkOrderID: "fea_sort"})
	if err != nil || conversation.Focus == nil || conversation.Focus.Label != "Sort the shelf" {
		t.Fatalf("focus = %+v, %v", conversation.Focus, err)
	}
	if _, err := service.Send(t.Context(), "prj_test", "Help me clarify it.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	if instructions := worker.puts[0].Instructions; !strings.Contains(instructions, "“Sort the shelf” (fea_sort, draft)") ||
		!strings.Contains(instructions, "propose write_brief") {
		t.Fatalf("instructions = %s", instructions)
	}
	if conversation, err := service.SetFocus(t.Context(), "prj_test", nil); err != nil || conversation.Focus != nil {
		t.Fatalf("cleared focus = %+v, %v", conversation.Focus, err)
	}
}

// Opened on a work order that already started, the assistant says so
// plainly, offers to pass the user's wishes to the working agent, and can
// point at Ask first, rather than clarifying it as if it were a draft.
func TestTheFocusTellsTheAssistantAWorkOrderAlreadyStarted(t *testing.T) {
	service, worker := newTestService(t)
	service.config.Projects = gapProjects{mode: project.AssistantModeBuilds}
	service.config.Features = &featuresStub{features: []feature.Feature{
		{ID: "fea_glossary", Title: "Add a beginner glossary", State: feature.StateImplementing},
	}}
	if _, err := service.SetFocus(t.Context(), "prj_test", &Focus{Kind: FocusWorkOrder, WorkOrderID: "fea_glossary"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Send(t.Context(), "prj_test", "Help me clarify it.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	instructions := worker.puts[0].Instructions
	for _, want := range []string{
		"“Add a beginner glossary” (fea_glossary, running (implementing))",
		"already started, so do not clarify it as if it were a draft",
		"recover_work_order with how message",
		"with Ask first, in Project settings or by telling you",
	} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("instructions lack %q:\n%s", want, instructions)
		}
	}
	if strings.Contains(instructions, "propose write_brief with everything you settled") {
		t.Fatal("the assistant was told to clarify a started work order as a draft")
	}
}

// Opened on company sign-in, the assistant carries the setup through for as
// long as the chip stays, and never takes the secret in the chat.
func TestTheSignInFocusCarriesTheSetup(t *testing.T) {
	service, worker := newTestService(t)
	if err := service.SetServerFacts(ServerFacts{Place: PlaceServer, Text: "Memory: 7.6 GB\x07\n\nHomelab: off"}); err != nil {
		t.Fatal(err)
	}
	conversation, err := service.SetFocus(t.Context(), "prj_test", &Focus{Kind: FocusSignIn})
	if err != nil || conversation.Focus == nil || conversation.Focus.Label != "Company sign-in" {
		t.Fatalf("focus = %+v, %v", conversation.Focus, err)
	}
	if _, err := service.Send(t.Context(), "prj_test", "Set up company sign-in.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	instructions := worker.puts[0].Instructions
	for _, want := range []string{
		"https://sign-in.<domain>/oauth2/callback",
		"Settings → Server → Company sign-in",
		"user type to Internal",
		"Never ask for the client secret in this chat",
		"never ask the user for any of it",
		"once for each of the server's domains",
		`the "<domain> people" group in authentik's admin`,
		"install_authentik with that domain",
		"Memory: 7.6 GB\nHomelab: off",
	} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("instructions miss %q", want)
		}
	}
}

// A server's facts keep several domains and their apps whole, and are cut
// only past what any server reports.
func TestServerFactsKeepSeveralDomains(t *testing.T) {
	line := "Domain: einarlogi.is, DNS as one wildcard record; company sign-in authentik on this server; " +
		"apps page on, behind company sign-in, at apps.einarlogi.is"
	several := strings.TrimSuffix(strings.Repeat(line+"\n", 18), "\n")
	if len(several) <= 1200 || len(several) > maxFocusFacts {
		t.Fatalf("the test's facts are %d bytes", len(several))
	}
	if kept := cleanFacts(several); kept != several {
		t.Fatalf("facts were cut to %d bytes", len(kept))
	}
	if kept := cleanFacts(strings.Repeat(several+"\n", 2)); len(kept) > maxFocusFacts+len("…") ||
		!strings.HasSuffix(kept, "…") {
		t.Fatalf("too many facts were kept: %d bytes", len(kept))
	}
}

// A chat outside any project may be focused on the user's server, such as
// serving their apps and their DNS, but not on a project's item.
func TestAChatOutsideProjectsMayFocusOnTheServer(t *testing.T) {
	service, worker := newTestService(t)
	if _, err := service.SetFocus(t.Context(), TopLevel, &Focus{Kind: FocusStack}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a top-level stack focus: %v", err)
	}
	conversation, err := service.SetFocus(t.Context(), TopLevel, &Focus{Kind: FocusServing})
	if err != nil || conversation.Focus == nil || conversation.Focus.Label != "Serving your apps" {
		t.Fatalf("focus = %+v, %v", conversation.Focus, err)
	}
	if _, err := service.Send(t.Context(), TopLevel, "Help me with my DNS.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	instructions := worker.puts[0].Instructions
	for _, want := range []string{
		"One wildcard record (recommended)",
		`"DNS only" (grey cloud)`,
		"Settings → Server → Homelab",
		"sudo commitarium-host pair",
		// Several domains, and the cards that set the server up.
		"needs an A record for @ too, and one for www",
		"Whoever runs the server sees and manages every domain on it",
		"propose add_domain with the domain and its DNS mode",
		"comes back to you as the card's result",
		"in a chat on serving apps or company sign-in, the server's setup cards",
	} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("instructions miss %q", want)
		}
	}
	if _, err := service.SetFocus(t.Context(), TopLevel, nil); err != nil {
		t.Fatalf("clearing it: %v", err)
	}
}

// A project's assistant knows the server's setup cards and that deploy_app
// may propose the app's address, and that logins and passwords stay with
// the user.
func TestAProjectTurnKnowsTheServerCards(t *testing.T) {
	service, worker := newTestService(t)
	if _, err := service.Send(t.Context(), "prj_test", "Put it on einarlogi.is.", "msg-1"); err != nil {
		t.Fatal(err)
	}
	instructions := worker.puts[0].Instructions
	for _, want := range []string{
		"deploy_app also proposes its address: domain",
		"add_domain (domain, how: wildcard or each_name)",
		"set_app_access (app: its main address",
		"set_homelab (how: on or off)",
		"authentik's admin account and adding people to it, and every password",
	} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("instructions miss %q", want)
		}
	}
}
