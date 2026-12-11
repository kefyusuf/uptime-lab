package application

import "errors"

var (
	// ErrInvalidCredentials is the single generic authentication failure:
	// unknown user, disabled user, wrong password, expired session, and
	// malformed session tokens are indistinguishable to callers.
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrInvalidUserInput is the stable invalid user administration input.
	ErrInvalidUserInput = errors.New("invalid user input")
	// ErrUserNotFound is the stable missing-user administration result.
	ErrUserNotFound = errors.New("user not found")
	// ErrUsernameTaken is the stable duplicate-username result.
	ErrUsernameTaken = errors.New("username taken")
	// ErrLastAdmin protects the final enabled admin from deletion,
	// disabling, or demotion.
	ErrLastAdmin = errors.New("last admin protected")
	// ErrPersistence is the stable identity persistence failure.
	ErrPersistence = errors.New("identity persistence failed")
)
