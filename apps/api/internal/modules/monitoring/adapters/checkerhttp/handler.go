package checkerhttp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/domain"
)

const (
	claimPath       = "/internal/checks/claim"
	checkPathPrefix = "/internal/checks/"
	resultSuffix    = "/result"
	// Valid result payloads are well under 200 bytes; 4096 is a generous cap.
	resultBodyLimit = 4096
)

var (
	errResultMalformed = errors.New("check result body malformed")
	errResultContract  = errors.New("check result body violates the contract")
)

type claimDueCheck interface {
	Execute(context.Context) (application.CheckWork, error)
}

type submitCheckResult interface {
	Execute(context.Context, string, application.SubmitCheckResultInput) error
}

// Handler adapts the internal Checker HTTP contract to Monitoring application use cases.
type Handler struct {
	claim  claimDueCheck
	submit submitCheckResult
	logger *slog.Logger
}

// SetLogger attaches the structured logger used for sanitized 5xx causes.
func (handler *Handler) SetLogger(logger *slog.Logger) {
	handler.logger = logger
}

func (handler *Handler) logServerError(event string, err error) {
	if handler.logger == nil {
		return
	}
	handler.logger.Error(
		"internal request failed",
		"event", event,
		"error_label", application.SanitizedErrorLabel(err),
	)
}

// NewHandler constructs the isolated internal Checker HTTP adapter.
func NewHandler(claim claimDueCheck, submit submitCheckResult) *Handler {
	return &Handler{
		claim:  claim,
		submit: submit,
	}
}

// ServeHTTP recognizes only the two internal Checker contract resource shapes.
func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	if request.URL.Path == claimPath {
		handler.serveClaim(writer, request)
		return
	}

	if rawCheckID, ok := resultCheckIDPathSegment(request.URL.Path); ok {
		handler.serveResult(writer, request, rawCheckID)
		return
	}

	writeProblem(writer, http.StatusNotFound, "The resource was not found.")
}

func (handler *Handler) serveClaim(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeMethodNotAllowed(writer, http.MethodPost)
		return
	}
	if request.ContentLength > 0 || len(request.TransferEncoding) > 0 {
		writeProblem(writer, http.StatusBadRequest, "Claim requests must not contain a body.")
		return
	}

	work, err := handler.claim.Execute(request.Context())
	if err != nil {
		if errors.Is(err, application.ErrNoDueCheck) {
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		handler.logServerError("checker_internal_error", err)
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}

	payload, err := json.Marshal(checkWorkResponse{
		CheckID:      work.CheckID.String(),
		MonitorID:    work.MonitorID.String(),
		TargetURL:    work.TargetURL.String(),
		TimeoutMS:    work.Timeout.Milliseconds(),
		MaxRedirects: work.MaxRedirects,
	})
	if err != nil {
		handler.logServerError("checker_internal_error", err)
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}

	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(payload)
}

func (handler *Handler) serveResult(writer http.ResponseWriter, request *http.Request, rawCheckID string) {
	if request.Method != http.MethodPut {
		writeMethodNotAllowed(writer, http.MethodPut)
		return
	}

	if _, err := domain.ParseCheckID(rawCheckID); err != nil {
		writeProblem(writer, http.StatusBadRequest, "checkId is not a valid UUID.")
		return
	}

	if request.ContentLength > resultBodyLimit {
		writeProblem(writer, http.StatusRequestEntityTooLarge, "The check result request exceeds the size limit.")
		return
	}

	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		writeProblem(writer, http.StatusUnsupportedMediaType, "Content-Type must be application/json.")
		return
	}

	request.Body = http.MaxBytesReader(writer, request.Body, resultBodyLimit)
	object, err := decodeStrictJSONObject(request)
	if err != nil {
		switch {
		case isMaxBytesError(err):
			writeProblem(writer, http.StatusRequestEntityTooLarge, "The check result request exceeds the size limit.")
		case errors.Is(err, errResultContract):
			writeProblem(writer, http.StatusUnprocessableEntity, "The request content violates the check result contract.")
		default:
			writeProblem(writer, http.StatusBadRequest, "The request content is malformed.")
		}
		return
	}

	input, err := parseSubmitCheckResultInput(object)
	if err != nil {
		writeProblem(writer, http.StatusUnprocessableEntity, "The request content violates the check result contract.")
		return
	}

	err = handler.submit.Execute(request.Context(), rawCheckID, input)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrInvalidCheckID):
			writeProblem(writer, http.StatusBadRequest, "checkId is not a valid UUID.")
		case errors.Is(err, application.ErrCheckRunNotFound):
			writeProblem(writer, http.StatusNotFound, "The check run was not found.")
		case errors.Is(err, application.ErrCheckRunConflict):
			writeProblem(writer, http.StatusConflict, "The check run cannot accept this result.")
		case errors.Is(err, domain.ErrInvalidCheckResult):
			writeProblem(writer, http.StatusUnprocessableEntity, "The request content violates the check result contract.")
		default:
			handler.logServerError("checker_internal_error", err)
			writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		}
		return
	}

	writer.WriteHeader(http.StatusNoContent)
}

func resultCheckIDPathSegment(path string) (string, bool) {
	if !strings.HasPrefix(path, checkPathPrefix) || !strings.HasSuffix(path, resultSuffix) {
		return "", false
	}

	segment := strings.TrimSuffix(strings.TrimPrefix(path, checkPathPrefix), resultSuffix)
	if segment == "" || strings.Contains(segment, "/") {
		return "", false
	}
	return segment, true
}

// decodeStrictJSONObject decodes one JSON object, rejecting duplicate keys
// and trailing content. A body-size overflow is returned unwrapped so the
// caller can map it to 413; shape violations return errResultContract and
// syntax errors return errResultMalformed.
func decodeStrictJSONObject(request *http.Request) (map[string]any, error) {
	decoder := json.NewDecoder(request.Body)
	decoder.UseNumber()

	open, err := decoder.Token()
	if err != nil {
		return nil, resultTokenError(err)
	}
	if open != json.Delim('{') {
		return nil, errResultContract
	}

	object := make(map[string]any)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, resultTokenError(err)
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, errResultContract
		}
		if _, exists := object[key]; exists {
			return nil, errResultContract
		}
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, resultTokenError(err)
		}
		object[key] = value
	}

	closing, err := decoder.Token()
	if err != nil {
		return nil, resultTokenError(err)
	}
	if closing != json.Delim('}') {
		return nil, errResultMalformed
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, resultTokenError(err)
	}
	return object, nil
}

func resultTokenError(err error) error {
	if isMaxBytesError(err) {
		return err
	}
	return errResultMalformed
}

func isMaxBytesError(err error) bool {
	var overflow *http.MaxBytesError
	return errors.As(err, &overflow)
}

func parseSubmitCheckResultInput(object map[string]any) (application.SubmitCheckResultInput, error) {

	rawKind, ok := object["kind"].(string)
	if !ok {
		return application.SubmitCheckResultInput{}, domain.ErrInvalidCheckResult
	}
	durationMS, ok := integerField(object, "durationMs")
	if !ok {
		return application.SubmitCheckResultInput{}, domain.ErrInvalidCheckResult
	}

	kind := domain.CheckResultKind(rawKind)
	if kind == domain.CheckResultHTTPResponse {
		if len(object) != 3 {
			return application.SubmitCheckResultInput{}, domain.ErrInvalidCheckResult
		}
		httpStatus64, ok := integerField(object, "httpStatus")
		if !ok {
			return application.SubmitCheckResultInput{}, domain.ErrInvalidCheckResult
		}
		httpStatus := int(httpStatus64)
		if _, err := domain.NewHTTPResponseResult(durationMS, httpStatus); err != nil {
			return application.SubmitCheckResultInput{}, err
		}
		return application.SubmitCheckResultInput{
			Kind:       kind,
			DurationMS: durationMS,
			HTTPStatus: &httpStatus,
		}, nil
	}

	if len(object) != 2 {
		return application.SubmitCheckResultInput{}, domain.ErrInvalidCheckResult
	}
	if _, err := domain.NewCheckFailureResult(kind, durationMS); err != nil {
		return application.SubmitCheckResultInput{}, err
	}
	return application.SubmitCheckResultInput{
		Kind:       kind,
		DurationMS: durationMS,
	}, nil
}

func integerField(object map[string]any, name string) (int64, bool) {
	raw, exists := object[name]
	if !exists {
		return 0, false
	}
	number, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	value, err := number.Int64()
	if err != nil {
		return 0, false
	}
	return value, true
}

type checkWorkResponse struct {
	CheckID      string `json:"checkId"`
	MonitorID    string `json:"monitorId"`
	TargetURL    string `json:"targetUrl"`
	TimeoutMS    int64  `json:"timeoutMs"`
	MaxRedirects int    `json:"maxRedirects"`
}

type problemResponse struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
}

func writeProblem(writer http.ResponseWriter, status int, detail string) {
	payload, err := json.Marshal(problemResponse{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
	})
	if err != nil {
		writer.WriteHeader(http.StatusInternalServerError)
		return
	}

	writer.Header().Set("Content-Type", "application/problem+json")
	writer.WriteHeader(status)
	_, _ = writer.Write(payload)
}

func writeMethodNotAllowed(writer http.ResponseWriter, allow string) {
	writer.Header().Set("Allow", allow)
	writeProblem(writer, http.StatusMethodNotAllowed, "The method is not allowed for this resource.")
}
