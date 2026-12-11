package monitoring

import (
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/application"
	"github.com/kefyusuf/uptime-lab/apps/api/internal/modules/monitoring/ports"
)

// Module groups the Monitoring application use cases without owning infrastructure.
type Module struct {
	RegisterMonitor        application.RegisterMonitor
	GetMonitor             application.GetMonitor
	GetLatestCheckResult   application.GetLatestCheckResult
	GetMonitorAvailability application.GetMonitorAvailability
	ListMonitors           application.ListMonitors
	GetMonitorScheduling   application.GetMonitorScheduling
	SetMonitorScheduling   application.SetMonitorScheduling
	DeleteMonitor          application.DeleteMonitor
	GetMonitorHistory      application.GetMonitorHistory
	EditMonitorTarget      application.EditMonitorTarget
	GetMonitorIncidents    application.GetMonitorIncidents
	ListOpenIncidents      application.ListOpenIncidents
	GetSystemStatus        application.GetSystemStatus
}

// NewModule composes Monitoring use cases from their inward-facing dependencies.
func NewModule(
	repository ports.MonitorRepository,
	latestResultRepository ports.LatestCheckResultRepository,
	idGenerator application.IDGenerator,
	clock application.Clock,
) Module {
	return Module{
		RegisterMonitor:        application.NewRegisterMonitor(repository, idGenerator, clock),
		GetMonitor:             application.NewGetMonitor(repository),
		GetLatestCheckResult:   application.NewGetLatestCheckResult(latestResultRepository),
		GetMonitorAvailability: application.NewGetMonitorAvailability(latestResultRepository, clock),
	}
}

// NewModuleWithInventory composes the bounded read without changing legacy construction.
func NewModuleWithInventory(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock) Module {
	module := NewModule(repository, latest, idGenerator, clock)
	module.ListMonitors = application.NewListMonitors(inventory)
	return module
}

// NewModuleWithScheduling adds durable scheduling to the public use cases.
func NewModuleWithScheduling(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock, scheduling ports.MonitorSchedulingRepository) Module {
	module := NewModuleWithInventory(repository, latest, inventory, idGenerator, clock)
	module.GetMonitorScheduling = application.NewGetMonitorScheduling(scheduling)
	module.SetMonitorScheduling = application.NewSetMonitorScheduling(scheduling)
	return module
}

// NewModuleWithDeletion adds the irreversible local removal to the public use cases.
func NewModuleWithDeletion(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock, scheduling ports.MonitorSchedulingRepository, deletion ports.MonitorDeletionRepository) Module {
	module := NewModuleWithScheduling(repository, latest, inventory, idGenerator, clock, scheduling)
	module.DeleteMonitor = application.NewDeleteMonitor(deletion)
	return module
}

// NewModuleWithHistory adds the bounded terminal-history read to the public use cases.
func NewModuleWithHistory(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock, scheduling ports.MonitorSchedulingRepository, deletion ports.MonitorDeletionRepository, history ports.MonitorHistoryRepository) Module {
	module := NewModuleWithDeletion(repository, latest, inventory, idGenerator, clock, scheduling, deletion)
	module.GetMonitorHistory = application.NewGetMonitorHistory(history)
	return module
}

// NewModuleWithTargetEdit adds the durable target edit to the public use cases.
func NewModuleWithTargetEdit(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock, scheduling ports.MonitorSchedulingRepository, deletion ports.MonitorDeletionRepository, history ports.MonitorHistoryRepository, targetEdit ports.MonitorTargetEditRepository) Module {
	module := NewModuleWithHistory(repository, latest, inventory, idGenerator, clock, scheduling, deletion, history)
	module.EditMonitorTarget = application.NewEditMonitorTarget(targetEdit)
	return module
}

// NewModuleWithIncidents adds the bounded durable-incident read to the public use cases.
func NewModuleWithIncidents(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock, scheduling ports.MonitorSchedulingRepository, deletion ports.MonitorDeletionRepository, history ports.MonitorHistoryRepository, targetEdit ports.MonitorTargetEditRepository, incidents ports.MonitorIncidentRepository) Module {
	module := NewModuleWithTargetEdit(repository, latest, inventory, idGenerator, clock, scheduling, deletion, history, targetEdit)
	module.GetMonitorIncidents = application.NewGetMonitorIncidents(incidents)
	return module
}

// NewModuleWithOpenIncidents adds the bounded cross-monitor open-incident read.
func NewModuleWithOpenIncidents(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock, scheduling ports.MonitorSchedulingRepository, deletion ports.MonitorDeletionRepository, history ports.MonitorHistoryRepository, targetEdit ports.MonitorTargetEditRepository, incidents ports.MonitorIncidentRepository, openIncidents ports.OpenIncidentRepository) Module {
	module := NewModuleWithIncidents(repository, latest, inventory, idGenerator, clock, scheduling, deletion, history, targetEdit, incidents)
	module.ListOpenIncidents = application.NewListOpenIncidents(openIncidents)
	return module
}

// NewModuleWithSystemStatus adds the operator-safe deployment status read.
func NewModuleWithSystemStatus(repository ports.MonitorRepository, latest ports.LatestCheckResultRepository, inventory ports.MonitorInventoryRepository, idGenerator application.IDGenerator, clock application.Clock, scheduling ports.MonitorSchedulingRepository, deletion ports.MonitorDeletionRepository, history ports.MonitorHistoryRepository, targetEdit ports.MonitorTargetEditRepository, incidents ports.MonitorIncidentRepository, openIncidents ports.OpenIncidentRepository, readiness ports.SystemReadiness) Module {
	module := NewModuleWithOpenIncidents(repository, latest, inventory, idGenerator, clock, scheduling, deletion, history, targetEdit, incidents, openIncidents)
	module.GetSystemStatus = application.NewGetSystemStatus(readiness)
	return module
}

// ExecutionModule groups the internal Checker execution use cases without owning infrastructure.
type ExecutionModule struct {
	ClaimDueCheck     application.ClaimDueCheck
	SubmitCheckResult application.SubmitCheckResult
}

// NewExecutionModule composes execution use cases from their inward-facing dependencies.
func NewExecutionModule(
	repository ports.CheckExecutionRepository,
	checkIDGenerator application.CheckIDGenerator,
	incidentIDGenerator application.IncidentIDGenerator,
	clock application.Clock,
) ExecutionModule {
	return ExecutionModule{
		ClaimDueCheck:     application.NewClaimDueCheck(repository, checkIDGenerator, clock),
		SubmitCheckResult: application.NewSubmitCheckResult(repository, incidentIDGenerator, clock),
	}
}
