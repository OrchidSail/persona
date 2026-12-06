package assistant

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/modelbulk"
	"github.com/nwverse/persona/server/internal/assistant/modelcatalog"
)

const catalogLookupMaxIDs = modelbulk.CatalogLookupMaxIDs
const catalogLookupMaxIDLen = modelbulk.CatalogLookupMaxIDLen

func (s *Service) providerCatalogRoutes() {
	s.handle("POST /api/v1/launchers/catalog", modelbulk.CatalogLookupHandler(
		func(w http.ResponseWriter, r *http.Request, dst any) error { return decodeBody(w, r, dst, 1<<20) },
		writeBodyErr,
		modelcatalog.Enrich,
	))
}
