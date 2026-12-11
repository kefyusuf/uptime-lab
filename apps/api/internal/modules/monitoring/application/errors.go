package application

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrInvalidInventoryQuery is the stable invalid inventory input result.
	ErrInvalidInventoryQuery = errors.New("invalid monitor inventory query")
	// ErrInvalidHistoryQuery is the stable invalid history input result.
	ErrInvalidHistoryQuery = errors.New("invalid monitor history query")
	// ErrInvalidIncidentQuery is the stable invalid incident input result.
	ErrInvalidIncidentQuery = errors.New("invalid monitor incident query")
	// ErrAvailabilityEvaluation is the stable invalid assessment or clock failure.
	ErrAvailabilityEvaluation = errors.New("availability evaluation failed")
	// ErrMonitorNotFound is the stable application-level not-found result.
	ErrMonitorNotFound = errors.New("monitor not found")

	// ErrNoTerminalCheckResult is the stable application-level known-Monitor-without-result outcome.
	ErrNoTerminalCheckResult = errors.New("no terminal check result")

	// ErrNoDueCheck is the stable application-level no-work result.
	ErrNoDueCheck = errors.New("no due check")

	// ErrCheckRunNotFound is the stable application-level unknown CheckRun result.
	ErrCheckRunNotFound = errors.New("check run not found")

	// ErrCheckRunConflict is the stable application-level terminalization conflict result.
	ErrCheckRunConflict = errors.New("check run conflict")

	// ErrPersistence is the stable application-level persistence failure.
	ErrPersistence = errors.New("monitor persistence failed")
)

// SanitizedErrorLabel reduces an error to a log-safe category label: stable
// sentinel names or concrete error types only, never messages. Messages can
// embed connection details or stored values, so they must stay out of logs.
func SanitizedErrorLabel(err error) string {
	if err == nil {
		return "none"
	}
	if errors.Is(err, ErrPersistence) {
		return "persistence"
	}
	var parts []string
	for current := err; current != nil && len(parts) < 3; current = errors.Unwrap(current) {
		label := fmt.Sprintf("%T", current)
		if label == "*fmt.wrapError" {
			continue
		}
		parts = append(parts, label)
	}
	if len(parts) == 0 {
		return "error"
	}
	return strings.Join(parts, ":")
}
