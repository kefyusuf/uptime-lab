package monitoringhttp

import (
	"encoding/json"
	"net/http"
	"strings"
)

const systemStatusPath = "/system/status"

type systemStatusResponse struct {
	Status              string `json:"status"`
	APIVersion          string `json:"apiVersion"`
	SchemaCompatibility string `json:"schemaCompatibility"`
}

// serveSystemStatus answers the operator-safe deployment status snapshot.
// No query is accepted; readiness failures are data, not HTTP errors.
func (handler *Handler) serveSystemStatus(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	rawTarget := request.RequestURI
	if rawTarget == "" {
		rawTarget = request.URL.RequestURI()
	}
	path, _, hasQuery := strings.Cut(rawTarget, "?")
	if path != systemStatusPath || hasQuery || request.ContentLength != 0 || len(request.TransferEncoding) != 0 {
		writeProblem(writer, 400, "The system status request is invalid.")
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(writer, http.MethodGet)
		return
	}

	status, err := handler.systemStatus.Execute(request.Context())
	if err != nil {
		handler.logServerError("http_internal_error", err)
		writeProblem(writer, 500, "The server could not complete the request.")
		return
	}

	statusText := "not_ready"
	schemaText := "incompatible"
	if status.Ready() {
		statusText = "ready"
	}
	if status.SchemaCompatible() {
		schemaText = "compatible"
	}
	payload, err := json.Marshal(systemStatusResponse{
		Status:              statusText,
		APIVersion:          status.APIVersion(),
		SchemaCompatibility: schemaText,
	})
	if err != nil {
		handler.logServerError("http_internal_error", err)
		writeProblem(writer, 500, "The server could not complete the request.")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(payload)
}
