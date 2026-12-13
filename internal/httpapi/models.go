package httpapi

import (
	"log"
	"net/http"
	"time"

	"github.com/EinarLogiOskars/commitarium/internal/modelcatalog"
	"github.com/EinarLogiOskars/commitarium/internal/project"
	"github.com/EinarLogiOskars/commitarium/internal/workerhttp"
)

type modelCatalogResponse struct {
	Catalogs []modelCatalogEntryResponse `json:"catalogs"`
}

type modelCatalogEntryResponse struct {
	Provider  project.AgentProvider `json:"provider"`
	Role      modelcatalog.Role     `json:"role"`
	Models    []workerhttp.Model    `json:"models"`
	FetchedAt *time.Time            `json:"fetched_at,omitempty"`
	LastError string                `json:"last_error,omitempty"`
	// SuggestedModel is the model a form starts from for this provider and
	// role (suggestedModel); empty while the catalog has none.
	SuggestedModel string `json:"suggested_model"`
}

func (api *API) listModelsHandler(w http.ResponseWriter, r *http.Request) {
	catalogs := api.modelCatalog.List(r.Context())
	writeJSON(w, http.StatusOK, newModelCatalogResponse(catalogs, api.modelPreferences(r.Context(), catalogs)), "model catalog")
}

func (api *API) refreshModelsHandler(w http.ResponseWriter, r *http.Request) {
	catalogs, err := api.modelCatalog.Refresh(r.Context())
	if err != nil {
		log.Printf("refresh worker model catalogs: %v", err)
	}
	writeJSON(w, http.StatusOK, newModelCatalogResponse(catalogs, api.modelPreferences(r.Context(), catalogs)), "model catalog")
}

func newModelCatalogResponse(catalogs []modelcatalog.Catalog, prefs modelPreferences) modelCatalogResponse {
	entries := make([]modelCatalogEntryResponse, len(catalogs))
	for index, catalog := range catalogs {
		entries[index] = modelCatalogEntryResponse{
			Provider: catalog.Provider, Role: catalog.Role, Models: catalog.Models,
			FetchedAt: catalog.FetchedAt, LastError: catalog.LastError,
			SuggestedModel: prefs.suggestedModel(catalog.Models),
		}
	}
	return modelCatalogResponse{Catalogs: entries}
}
