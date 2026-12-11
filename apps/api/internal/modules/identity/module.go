package identity

import (
	"time"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/domain"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/identity/ports"
)

// Module groups the operator identity use cases.
type Module struct {
	Login           application.Login
	Logout          application.Logout
	ValidateSession application.ValidateSession
	BootstrapAdmin  application.BootstrapAdmin
	CreateUser      application.CreateUser
	ListUsers       application.ListUsers
	SetUserRole     application.SetUserRole
	SetUserDisabled application.SetUserDisabled
	DeleteUser      application.DeleteUser
}

// NewModule composes the identity use cases from their inward-facing
// dependencies. Bootstrap credentials (possibly empty) let the first login
// self-heal an empty user store created after the API first booted.
func NewModule(users ports.UserRepository, sessions ports.SessionRepository, now func() time.Time, newID func() (domain.UserID, error), bootstrapUsername, bootstrapPassword string) Module {
	return Module{
		Login:           application.NewLogin(users, sessions, now, bootstrapUsername, bootstrapPassword),
		Logout:          application.NewLogout(sessions),
		ValidateSession: application.NewValidateSession(sessions, now),
		BootstrapAdmin:  application.NewBootstrapAdmin(users, now, newID),
		CreateUser:      application.NewCreateUser(users, now, newID),
		ListUsers:       application.NewListUsers(users),
		SetUserRole:     application.NewSetUserRole(users),
		SetUserDisabled: application.NewSetUserDisabled(users),
		DeleteUser:      application.NewDeleteUser(users),
	}
}
