package ports

import "context"

// SystemReadiness is the schema-compatibility verdict capability consumed by
// the system status read. The migrations compatibility checker satisfies it
// structurally; failures are reported as data (not_ready), never leaked as
// infrastructure detail.
type SystemReadiness interface {
	Check(context.Context) error
}
