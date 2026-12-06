// Package api enthält die Handler der REST-API /api/v1. Schnittstellen und
// Typen kommen aus dem generierten Paket apigen (Quelle: api/openapi.yaml).
package api

import (
	"context"

	"github.com/PanPakaPancake/DaemonicaRMM/server/internal/api/apigen"
)

// Server implementiert die vom Vertrag erzeugte StrictServerInterface.
type Server struct{}

var _ apigen.StrictServerInterface = (*Server)(nil)

// New liefert den API-Server.
func New() *Server { return &Server{} }

// GetApiVersion liefert nur die Hauptversion des Vertrags, keine Build- oder
// Systeminformationen (Fingerprinting).
func (s *Server) GetApiVersion(_ context.Context, _ apigen.GetApiVersionRequestObject) (apigen.GetApiVersionResponseObject, error) { //nolint:revive // Name vom Generator vorgegeben
	return apigen.GetApiVersion200JSONResponse{Api: apigen.V1}, nil
}
