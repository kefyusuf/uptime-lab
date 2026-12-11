package identityhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/ports"
)

var testNow = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

type fakeUsersRepo struct{ users []application.User }

func (fake *fakeUsersRepo) Execute(context.Context) ([]application.User, error) {
	return fake.users, nil
}

type loginStub struct {
	token string
	user  application.User
	err   error
	calls int
}

func (stub *loginStub) Execute(context.Context, string, string) (application.LoginResult, error) {
	stub.calls++
	if stub.err != nil {
		return application.LoginResult{}, stub.err
	}
	return application.LoginResult{Token: stub.token, User: stub.user}, nil
}

type logoutStub struct{ gotToken string }

func (stub *logoutStub) Execute(_ context.Context, token string) error {
	stub.gotToken = token
	return nil
}

type createUserStub struct {
	user application.User
	err  error
}

func (stub *createUserStub) Execute(_ context.Context, username, _ string, role domain.Role) (application.User, error) {
	if stub.err != nil {
		return application.User{}, stub.err
	}
	return stub.user, nil
}

type deleteUserStub struct {
	actor, target domain.UserID
	err           error
}

func (stub *deleteUserStub) Execute(_ context.Context, actor, target domain.UserID) error {
	stub.actor = actor
	stub.target = target
	return stub.err
}

// memoryUsers is a minimal in-memory ports.UserRepository for seeding views.
type memoryUsers struct {
	byName map[string]ports.UserRecord
}

func newMemoryUsers() *memoryUsers {
	return &memoryUsers{byName: map[string]ports.UserRecord{}}
}

func (repo *memoryUsers) CreateUser(_ context.Context, record ports.UserRecord) error {
	if _, exists := repo.byName[record.Username]; exists {
		return ports.ErrUsernameTaken
	}
	repo.byName[record.Username] = record
	return nil
}

func (repo *memoryUsers) GetUserByUsername(_ context.Context, username string) (ports.UserRecord, error) {
	record, ok := repo.byName[username]
	if !ok {
		return ports.UserRecord{}, ports.ErrUserNotFound
	}
	return record, nil
}

func (repo *memoryUsers) GetUserByID(context.Context, domain.UserID) (ports.UserRecord, error) {
	return ports.UserRecord{}, ports.ErrUserNotFound
}

func (repo *memoryUsers) ListUsers(context.Context) ([]ports.UserRecord, error) {
	return nil, nil
}

func (repo *memoryUsers) CountUsers(context.Context) (int, error) { return len(repo.byName), nil }

func (repo *memoryUsers) CountEnabledAdmins(context.Context) (int, error) { return 0, nil }

func (repo *memoryUsers) SetUserRole(context.Context, domain.UserID, domain.Role) error {
	return nil
}

func (repo *memoryUsers) SetUserDisabled(context.Context, domain.UserID, bool) error {
	return nil
}

func (repo *memoryUsers) DeleteUser(context.Context, domain.UserID) error { return nil }

func identityHandlerForTest(t *testing.T, login loginUseCase, logout logoutUseCase, create createUserUseCase, list listUsersUseCase, setRole setUserRoleUseCase, setDisabled setUserDisabledUseCase, del deleteUserUseCase) *Handler {
	t.Helper()
	return NewHandler(login, logout, create, list, setRole, setDisabled, del, func() time.Time { return testNow }, false)
}

func withIdentity(request *http.Request, role string) *http.Request {
	return request.WithContext(domain.WithIdentity(request.Context(), domain.Identity{
		UserID:   "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2",
		Username: "actor1",
		Role:     domain.Role(role),
	}))
}

func TestLoginSetsCookieAndRejectsGenerically(t *testing.T) {
	// Build a real user view through the application create use case.
	creator := application.NewCreateUser(newMemoryUsers(), func() time.Time { return testNow }, func() (domain.UserID, error) {
		return domain.ParseUserID("018f22d3-1d6a-7cc0-a37b-46fc3fafdcb2")
	})
	user, err := creator.Execute(context.Background(), "operator1", "correct-horse-battery", domain.RoleOperator)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}

	stub := &loginStub{token: "opaque-token", user: user}
	handler := identityHandlerForTest(t, stub, &logoutStub{}, &createUserStub{}, &fakeUsersRepo{}, nil, nil, &deleteUserStub{})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"operator1","password":"correct-horse-battery"}`)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != domain.SessionCookieName || cookies[0].Value != "opaque-token" || !cookies[0].HttpOnly {
		t.Fatalf("cookies = %+v", cookies)
	}
	var decoded struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Username != "operator1" || decoded.Role != "operator" {
		t.Fatalf("body user = %+v", decoded)
	}

	stub.err = application.ErrInvalidCredentials
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"operator1","password":"wrong-password"}`)))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("bad login status = %d, want 401; body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "operator1") {
		t.Fatalf("login error leaked username: %s", recorder.Body.String())
	}
}

func TestLoginThrottleReturns429(t *testing.T) {
	stub := &loginStub{err: application.ErrInvalidCredentials}
	handler := identityHandlerForTest(t, stub, &logoutStub{}, &createUserStub{}, &fakeUsersRepo{}, nil, nil, &deleteUserStub{})
	for attempt := 0; attempt < 5; attempt++ {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"victim","password":"wrong-password"}`)))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", attempt, recorder.Code)
		}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"victim","password":"wrong-password"}`)))
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("throttled status = %d, want 429; body=%s", recorder.Code, recorder.Body.String())
	}
	if stub.calls != 5 {
		t.Fatalf("login calls = %d, want 5 (6th throttled before use case)", stub.calls)
	}
}

func TestMeRequiresIdentity(t *testing.T) {
	handler := identityHandlerForTest(t, &loginStub{}, &logoutStub{}, &createUserStub{}, &fakeUsersRepo{}, nil, nil, &deleteUserStub{})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/auth/me", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous me status = %d, want 401", recorder.Code)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, withIdentity(httptest.NewRequest(http.MethodGet, "/auth/me", nil), "viewer"))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"role":"viewer"`) {
		t.Fatalf("viewer me = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminUsersRequireAdminRole(t *testing.T) {
	handler := identityHandlerForTest(t, &loginStub{}, &logoutStub{}, &createUserStub{}, &fakeUsersRepo{}, nil, nil, &deleteUserStub{})

	for _, role := range []string{"viewer", "operator"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, withIdentity(httptest.NewRequest(http.MethodGet, "/admin/users", nil), role))
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s list users status = %d, want 403", role, recorder.Code)
		}
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, withIdentity(httptest.NewRequest(http.MethodGet, "/admin/users", nil), "admin"))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"items":[]`) {
		t.Fatalf("admin list users = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestAdminDeleteUserPassesActor(t *testing.T) {
	del := &deleteUserStub{}
	handler := identityHandlerForTest(t, &loginStub{}, &logoutStub{}, &createUserStub{}, &fakeUsersRepo{}, nil, nil, del)
	recorder := httptest.NewRecorder()
	target := "018f22d3-1d6a-7cc0-a37b-46fc3fafdcb3"
	handler.ServeHTTP(recorder, withIdentity(httptest.NewRequest(http.MethodDelete, "/admin/users/"+target+"/delete", nil), "admin"))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204; body=%s", recorder.Code, recorder.Body.String())
	}
	if del.target.String() != target {
		t.Fatalf("delete target = %s, want %s", del.target, target)
	}
}

func TestLoginRejectsUnknownFieldsAndWrongMethod(t *testing.T) {
	handler := identityHandlerForTest(t, &loginStub{}, &logoutStub{}, &createUserStub{}, &fakeUsersRepo{}, nil, nil, &deleteUserStub{})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"a","password":"b","extra":true}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d, want 400", recorder.Code)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET login = %d allow=%q, want 405 POST", recorder.Code, recorder.Header().Get("Allow"))
	}
}
