package monitoringhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

const openIncidentsPath = "/incidents"

type openIncidentResponse struct {
	IncidentID    string                `json:"incidentId"`
	MonitorID     string                `json:"monitorId"`
	OpenedAt      time.Time             `json:"openedAt"`
	OpeningReason domain.IncidentReason `json:"openingReason"`
}

func encodeOpenIncidentPage(candidates []application.OpenIncident, limit int) ([]byte, error) {
	if limit < 1 || limit > 50 || len(candidates) > limit+1 {
		return nil, application.ErrPersistence
	}
	items := make([]openIncidentResponse, 0, limit)
	used := 128
	for _, candidate := range candidates {
		if len(items) == limit {
			break
		}
		entry := openIncidentResponse{
			IncidentID:    candidate.IncidentID().String(),
			MonitorID:     candidate.MonitorID().String(),
			OpenedAt:      candidate.OpenedAt(),
			OpeningReason: candidate.OpeningReason(),
		}
		encoded, err := json.Marshal(entry)
		if err != nil {
			return nil, application.ErrPersistence
		}
		cost := len(encoded)
		if len(items) > 0 {
			cost++
		}
		if used+cost > incidentsBodyLimit {
			if len(items) == 0 {
				return nil, application.ErrPersistence
			}
			break
		}
		items = append(items, entry)
		used += cost
	}
	var next *string
	if len(items) < len(candidates) {
		last := candidates[len(items)-1]
		token, err := application.EncodeIncidentCursor(ports.IncidentAnchor{OpenedAt: last.OpenedAt(), IncidentID: last.IncidentID()})
		if err != nil {
			return nil, application.ErrPersistence
		}
		next = &token
	}
	payload, err := json.Marshal(struct {
		Items      []openIncidentResponse `json:"items"`
		NextCursor *string                `json:"nextCursor"`
	}{items, next})
	if err != nil || len(payload) > incidentsBodyLimit {
		return nil, application.ErrPersistence
	}
	return payload, nil
}

// serveOpenIncidents answers the bounded cross-monitor open-incident read
// with the per-monitor incidents query grammar and budget conventions.
func (handler *Handler) serveOpenIncidents(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	rawTarget := request.RequestURI
	if rawTarget == "" {
		rawTarget = request.URL.RequestURI()
	}
	path, query, hasQuery := strings.Cut(rawTarget, "?")
	if path != openIncidentsPath || (hasQuery && query == "") || request.ContentLength != 0 || len(request.TransferEncoding) != 0 {
		writeProblem(writer, 400, "The open incident query is invalid.")
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(writer, http.MethodGet)
		return
	}

	input, err := parseIncidentsQuery(query)
	if err != nil {
		writeProblem(writer, 400, "The open incident query is invalid.")
		return
	}
	page, err := handler.openIncidents.Execute(request.Context(), input)
	if err != nil {
		switch {
		case errors.Is(err, application.ErrInvalidIncidentQuery):
			writeProblem(writer, 400, "The open incident query is invalid.")
		default:
			handler.logServerError("http_internal_error", err)
			writeProblem(writer, 500, "The server could not complete the request.")
		}
		return
	}
	payload, err := encodeOpenIncidentPage(page.Items, page.Limit)
	if err != nil {
		handler.logServerError("http_internal_error", err)
		writeProblem(writer, 500, "The server could not complete the request.")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(payload)
}
