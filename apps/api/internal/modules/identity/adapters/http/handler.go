package identityhttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
)

const maxIdentityBodyBytes = 4096

type loginUseCase interface {
	Execute(context.Context, string, string) (application.LoginResult, error)
}

type logoutUseCase interface {
	Execute(context.Context, string) error
}

type createUserUseCase interface {
	Execute(context.Context, string, string, domain.Role) (application.User, error)
}

type listUsersUseCase interface {
	Execute(context.Context) ([]application.User, error)
}

type setUserRoleUseCase interface {
	Execute(context.Context, domain.UserID, domain.Role) error
}

type setUserDisabledUseCase interface {
	Execute(context.Context, domain.UserID, bool) error
}

type deleteUserUseCase interface {
	Execute(context.Context, domain.UserID, domain.UserID) error
}

// Handler adapts the identity HTTP contract (login/logout/me and admin user
// administration) to the identity use cases.
type Handler struct {
	login         loginUseCase
	logout        logoutUseCase
	createUser    createUserUseCase
	listUsers     listUsersUseCase
	setUserRole   setUserRoleUseCase
	setDisabled   setUserDisabledUseCase
	deleteUser    deleteUserUseCase
	throttle      *loginThrottle
	cookieSecure  bool
	sessionMaxAge int
	logger        *slog.Logger
}

// NewHandler constructs the identity HTTP adapter.
func NewHandler(
	login loginUseCase,
	logout logoutUseCase,
	createUser createUserUseCase,
	listUsers listUsersUseCase,
	setUserRole setUserRoleUseCase,
	setDisabled setUserDisabledUseCase,
	deleteUser deleteUserUseCase,
	now func() time.Time,
	cookieSecure bool,
) *Handler {
	return &Handler{
		login:         login,
		logout:        logout,
		createUser:    createUser,
		listUsers:     listUsers,
		setUserRole:   setUserRole,
		setDisabled:   setDisabled,
		deleteUser:    deleteUser,
		throttle:      newLoginThrottle(now),
		cookieSecure:  cookieSecure,
		sessionMaxAge: int((12 * time.Hour).Seconds()),
	}
}

// SetLogger attaches the structured logger used for sanitized 5xx causes.
func (handler *Handler) SetLogger(logger *slog.Logger) {
	handler.logger = logger
}

func (handler *Handler) logServerError(err error) {
	if handler.logger != nil {
		handler.logger.Error(
			"identity request failed",
			"event", "identity_internal_error",
			"error_label", fmt.Sprintf("%T", err),
		)
	}
}

// ServeHTTP recognizes only the contracted identity routes.
func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	if request.URL.RawQuery != "" {
		writeProblem(writer, http.StatusBadRequest, "Invalid identity request.")
		return
	}
	switch {
	case request.URL.Path == "/auth/login":
		handler.serveLogin(writer, request)
	case request.URL.Path == "/auth/logout":
		handler.serveLogout(writer, request)
	case request.URL.Path == "/auth/me":
		handler.serveMe(writer, request)
	case request.URL.Path == "/admin/users":
		handler.serveUsers(writer, request)
	default:
		if id, action, ok := parseAdminUserAction(request.URL.Path); ok {
			handler.serveAdminUserAction(writer, request, id, action)
			return
		}
		writeProblem(writer, http.StatusNotFound, "The resource was not found.")
	}
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (handler *Handler) serveLogin(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodPost {
		methodNotAllowed(writer, http.MethodPost)
		return
	}
	var body loginRequest
	if !decodeStrictJSON(writer, request, &body) {
		return
	}
	key := body.Username + "|" + clientIP(request)
	if retryAfter, ok := handler.throttle.Allow(key); !ok {
		writer.Header().Set("Retry-After", fmt.Sprintf("%d", int(retryAfter.Seconds())+1))
		writeProblem(writer, http.StatusTooManyRequests, "Too many failed login attempts. Try again later.")
		return
	}
	result, err := handler.login.Execute(request.Context(), body.Username, body.Password)
	if err != nil {
		if errors.Is(err, application.ErrInvalidCredentials) {
			handler.throttle.RecordFailure(key)
			writeProblem(writer, http.StatusUnauthorized, "Invalid credentials.")
			return
		}
		handler.logServerError(err)
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}
	handler.throttle.Clear(key)
	http.SetCookie(writer, handler.sessionCookie(result.Token, false))
	payload, err := json.Marshal(struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
	}{result.User.ID().String(), result.User.Username(), string(result.User.Role())})
	if err != nil {
		handler.logServerError(err)
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(payload)
}

func (handler *Handler) serveLogout(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodPost {
		methodNotAllowed(writer, http.MethodPost)
		return
	}
	token := ""
	if cookie, err := request.Cookie(domain.SessionCookieName); err == nil {
		token = cookie.Value
	}
	if err := handler.logout.Execute(request.Context(), token); err != nil {
		handler.logServerError(err)
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}
	http.SetCookie(writer, handler.sessionCookie("", true))
	writer.WriteHeader(http.StatusNoContent)
}

func (handler *Handler) serveMe(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method != http.MethodGet {
		methodNotAllowed(writer, http.MethodGet)
		return
	}
	identity, ok := domain.IdentityFromContext(request.Context())
	if !ok {
		writeProblem(writer, http.StatusUnauthorized, "The credentials are invalid.")
		return
	}
	payload, err := json.Marshal(struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
	}{identity.UserID, identity.Username, string(identity.Role)})
	if err != nil {
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(payload)
}

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func (handler *Handler) serveUsers(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	if _, ok := handler.requireAdmin(writer, request); !ok {
		return
	}
	switch request.Method {
	case http.MethodGet:
		users, err := handler.listUsers.Execute(request.Context())
		if err != nil {
			handler.logServerError(err)
			writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
			return
		}
		writeUserList(writer, users)
	case http.MethodPost:
		var body createUserRequest
		if !decodeStrictJSON(writer, request, &body) {
			return
		}
		user, err := handler.createUser.Execute(request.Context(), body.Username, body.Password, domain.Role(body.Role))
		if err != nil {
			handler.writeUserError(writer, err)
			return
		}
		writeUser(writer, http.StatusCreated, user)
	default:
		methodNotAllowed(writer, "GET, POST")
	}
}

func (handler *Handler) serveAdminUserAction(writer http.ResponseWriter, request *http.Request, id domain.UserID, action string) {
	writer.Header().Set("Cache-Control", "no-store")
	identity, ok := handler.requireAdmin(writer, request)
	if !ok {
		return
	}
	switch action {
	case "role":
		if request.Method != http.MethodPatch {
			methodNotAllowed(writer, http.MethodPatch)
			return
		}
		var body struct {
			Role string `json:"role"`
		}
		if !decodeStrictJSON(writer, request, &body) {
			return
		}
		if err := handler.setUserRole.Execute(request.Context(), id, domain.Role(body.Role)); err != nil {
			handler.writeUserError(writer, err)
			return
		}
	case "disabled":
		if request.Method != http.MethodPatch {
			methodNotAllowed(writer, http.MethodPatch)
			return
		}
		var body struct {
			Disabled bool `json:"disabled"`
		}
		if !decodeStrictJSON(writer, request, &body) {
			return
		}
		if err := handler.setDisabled.Execute(request.Context(), id, body.Disabled); err != nil {
			handler.writeUserError(writer, err)
			return
		}
	case "delete":
		if request.Method != http.MethodDelete {
			methodNotAllowed(writer, http.MethodDelete)
			return
		}
		actorID, _ := domain.ParseUserID(identity.UserID)
		if err := handler.deleteUser.Execute(request.Context(), actorID, id); err != nil {
			handler.writeUserError(writer, err)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	// Role/disabled mutations return the updated user for convenience.
	users, err := handler.listUsers.Execute(request.Context())
	if err != nil {
		handler.logServerError(err)
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}
	for _, user := range users {
		if user.ID() == id {
			writeUser(writer, http.StatusOK, user)
			return
		}
	}
	writeProblem(writer, http.StatusNotFound, "The user was not found.")
}

func (handler *Handler) requireAdmin(writer http.ResponseWriter, request *http.Request) (domain.Identity, bool) {
	identity, ok := domain.IdentityFromContext(request.Context())
	if !ok {
		writeProblem(writer, http.StatusUnauthorized, "The credentials are invalid.")
		return domain.Identity{}, false
	}
	if identity.Role != domain.RoleAdmin {
		writeProblem(writer, http.StatusForbidden, "The admin role is required.")
		return domain.Identity{}, false
	}
	return identity, true
}

func (handler *Handler) writeUserError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, application.ErrInvalidUserInput):
		writeProblem(writer, http.StatusBadRequest, "The user request is invalid.")
	case errors.Is(err, application.ErrUsernameTaken):
		writeProblem(writer, http.StatusConflict, "The username is already taken.")
	case errors.Is(err, application.ErrLastAdmin):
		writeProblem(writer, http.StatusConflict, "The last admin cannot be removed or demoted.")
	case errors.Is(err, application.ErrUserNotFound):
		writeProblem(writer, http.StatusNotFound, "The user was not found.")
	default:
		handler.logServerError(err)
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
	}
}

func (handler *Handler) sessionCookie(token string, clear bool) *http.Cookie {
	maxAge := handler.sessionMaxAge
	if clear {
		token = ""
		maxAge = -1
	}
	return &http.Cookie{
		Name:     domain.SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   handler.cookieSecure,
		SameSite: http.SameSiteLaxMode,
	}
}

func parseAdminUserAction(path string) (domain.UserID, string, bool) {
	const prefix = "/admin/users/"
	if !strings.HasPrefix(path, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(path, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" {
		return "", "", false
	}
	id, err := domain.ParseUserID(parts[0])
	if err != nil {
		return "", "", false
	}
	switch parts[1] {
	case "role":
		return id, "role", true
	case "disabled":
		return id, "disabled", true
	case "delete":
		return id, "delete", true
	}
	return "", "", false
}

func clientIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return request.RemoteAddr
	}
	return host
}

func decodeStrictJSON(writer http.ResponseWriter, request *http.Request, target any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, maxIdentityBodyBytes)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeProblem(writer, http.StatusBadRequest, "The request body is invalid.")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeProblem(writer, http.StatusBadRequest, "The request body is invalid.")
		return false
	}
	return true
}

type userResponse struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"createdAt"`
}

func toUserResponse(user application.User) userResponse {
	return userResponse{
		ID:        user.ID().String(),
		Username:  user.Username(),
		Role:      string(user.Role()),
		Disabled:  user.Disabled(),
		CreatedAt: user.CreatedAt(),
	}
}

func writeUser(writer http.ResponseWriter, status int, user application.User) {
	payload, err := json.Marshal(toUserResponse(user))
	if err != nil {
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write(payload)
}

func writeUserList(writer http.ResponseWriter, users []application.User) {
	items := make([]userResponse, 0, len(users))
	for _, user := range users {
		items = append(items, toUserResponse(user))
	}
	payload, err := json.Marshal(struct {
		Items []userResponse `json:"items"`
	}{items})
	if err != nil {
		writeProblem(writer, http.StatusInternalServerError, "The server could not complete the request.")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(payload)
}
