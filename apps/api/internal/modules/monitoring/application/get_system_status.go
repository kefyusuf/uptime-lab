package application

import (
	"context"
	"errors"

	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

// SystemAPIVersion is the public API version reported by the system status
// read. It mirrors info.version in contracts/openapi/public.yaml and must be
// bumped with it.
const SystemAPIVersion = "0.1.0"

// SystemStatus is the operator-safe snapshot of deployment status: a closed
// readiness verdict, the API version, and schema compatibility. It carries
// no addresses, credentials, or dependency details.
type SystemStatus struct {
	ready            bool
	apiVersion       string
	schemaCompatible bool
}

// Ready reports whether the readiness verdict passed.
func (status SystemStatus) Ready() bool {
	return status.ready
}

// APIVersion returns the public API version string.
func (status SystemStatus) APIVersion() string {
	return status.apiVersion
}

// SchemaCompatible reports whether the persisted schema matches the API.
func (status SystemStatus) SchemaCompatible() bool {
	return status.schemaCompatible
}

// GetSystemStatus reads the deployment status snapshot.
type GetSystemStatus struct {
	readiness ports.SystemReadiness
}

// NewGetSystemStatus constructs the system status read.
func NewGetSystemStatus(readiness ports.SystemReadiness) GetSystemStatus {
	return GetSystemStatus{readiness: readiness}
}

// Execute reports readiness as data: a failed compatibility check is a
// not_ready snapshot, not an error. Only context termination propagates.
func (useCase GetSystemStatus) Execute(ctx context.Context) (SystemStatus, error) {
	if err := ctx.Err(); err != nil {
		return SystemStatus{}, err
	}
	status := SystemStatus{
		ready:            false,
		apiVersion:       SystemAPIVersion,
		schemaCompatible: false,
	}
	if useCase.readiness == nil {
		return status, nil
	}
	if err := useCase.readiness.Check(ctx); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return SystemStatus{}, err
		}
		return status, nil
	}
	status.ready = true
	status.schemaCompatible = true
	return status, nil
}
