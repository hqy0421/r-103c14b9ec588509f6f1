package httpapi

import (
	"net/http"

	"ribbonrelay/internal/band"
	"ribbonrelay/internal/workroom"
)

// bandInspectInput pairs a segmented order specification with the observed
// continuous plan (typically the JSON returned by /v1/band/compile).
type bandInspectInput struct {
	Spec     band.Spec `json:"spec"`
	Observed band.Plan `json:"observed"`
}

func bandInspect(body bandInspectInput) (band.Report, error) {
	return band.Inspect(body.Spec, body.Observed.Plan)
}

func bandRoutes(mux *http.ServeMux, room *workroom.Room) {
	mux.HandleFunc("POST /v1/band/compile", jsonAction(http.StatusOK, band.Compile))
	mux.HandleFunc("POST /v1/band/inspect", jsonAction(http.StatusOK, bandInspect))
	mux.HandleFunc("POST /v1/band/orders", jsonAction(http.StatusCreated, func(spec band.Spec) (workroom.Status, error) {
		status, _, err := room.OpenBand(spec)
		return status, err
	}))
}
