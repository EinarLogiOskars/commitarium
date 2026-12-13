package conversations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The server's facts (THIN_CLIENT_PLAN.md, T1): the host describes where
// Commitarium runs, its domains, sign-in, apps page and deployed apps, and
// sends it whenever it changes. They are kept on disk, so Mayka reads them
// in every chat whether or not any app is open.

const (
	// PlaceServer is a host on a server, with its own domains and apps.
	PlaceServer = "server"
	// PlaceComputer is a host on the user's own computer: no server.
	PlaceComputer = "computer"
	// maxServerApps bounds the apps a report names.
	maxServerApps = 200
	// maxAppAddress bounds one app's address.
	maxAppAddress = 300
)

// ServerFacts is what the host last reported.
type ServerFacts struct {
	// Place is PlaceServer or PlaceComputer.
	Place string `json:"place"`
	// Text is its description, in short lines for Mayka.
	Text string `json:"text"`
	// Apps are the deployed apps' main addresses, so a project's chat knows
	// which one is its own.
	Apps []ServerApp `json:"apps,omitempty"`
}

// ServerApp is one deployed app's main address.
type ServerApp struct {
	ProjectID string `json:"project_id"`
	Address   string `json:"address"`
}

func (service *Service) serverFactsPath() string {
	return filepath.Join(service.config.Root, "server-facts.json")
}

// loadServerFacts reads what the host last reported, if it ever did.
func (service *Service) loadServerFacts() {
	contents, err := os.ReadFile(service.serverFactsPath())
	if err != nil {
		return
	}
	var facts ServerFacts
	if json.Unmarshal(contents, &facts) != nil {
		return
	}
	if cleaned, err := cleanServerFacts(facts); err == nil {
		service.serverFacts.Store(&cleaned)
	}
}

// cleanServerFacts checks a report and keeps it bounded, without control
// characters.
func cleanServerFacts(facts ServerFacts) (ServerFacts, error) {
	if facts.Place != PlaceServer && facts.Place != PlaceComputer {
		return ServerFacts{}, fmt.Errorf("%w: place is server or computer", ErrInvalid)
	}
	cleaned := ServerFacts{Place: facts.Place, Text: cleanFacts(facts.Text)}
	if cleaned.Text == "" {
		return ServerFacts{}, fmt.Errorf("%w: the facts are empty", ErrInvalid)
	}
	if len(facts.Apps) > maxServerApps {
		return ServerFacts{}, fmt.Errorf("%w: too many apps", ErrInvalid)
	}
	for _, app := range facts.Apps {
		address := bounded(cleanFacts(strings.ReplaceAll(app.Address, "\n", " ")), maxAppAddress)
		if !inProject(app.ProjectID) || address == "" {
			return ServerFacts{}, fmt.Errorf("%w: each app names its project and address", ErrInvalid)
		}
		cleaned.Apps = append(cleaned.Apps, ServerApp{ProjectID: app.ProjectID, Address: address})
	}
	return cleaned, nil
}

// SetServerFacts keeps what the host reported, for every chat's next turn.
func (service *Service) SetServerFacts(facts ServerFacts) error {
	cleaned, err := cleanServerFacts(facts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(service.config.Root, 0o700); err != nil {
		return ErrUnavailable
	}
	if err := writeJSON(service.serverFactsPath(), cleaned); err != nil {
		return err
	}
	service.serverFacts.Store(&cleaned)
	return nil
}

// OnComputer says the host last reported running on the user's computer.
func (service *Service) OnComputer() bool {
	facts := service.serverFacts.Load()
	return facts != nil && facts.Place == PlaceComputer
}

// serverFactsFor hands Mayka what the host last reported, in every chat, so
// she never asks what Commitarium already knows; in a project's chat, with
// which app is its own.
func (service *Service) serverFactsFor(scope string) string {
	facts := service.serverFacts.Load()
	if facts == nil {
		return ""
	}
	if facts.Place == PlaceComputer {
		return "\n\nWhere Commitarium runs, as its host reports:\n" + facts.Text
	}
	text := "\n\nWhat the user's server last reported about itself: its domains, company sign-in, apps pages, and " +
		"the deployed apps with their addresses, main first. Use it; never ask the user for any of it, and if " +
		"something here may have changed since, say what you see and let them correct you:\n" + facts.Text
	for _, app := range facts.Apps {
		if app.ProjectID == scope {
			text += "\nThis project's app is at " + app.Address
		}
	}
	return text
}
