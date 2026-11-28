package httptransport

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/internal/usecase/assets"
	"github.com/kinstall/kinstall/internal/usecase/config"
	"github.com/kinstall/kinstall/internal/usecase/delivery"
	"github.com/kinstall/kinstall/internal/usecase/deploy"
	"github.com/kinstall/kinstall/internal/usecase/foundation"
	"github.com/kinstall/kinstall/internal/usecase/gateway"
	"github.com/kinstall/kinstall/internal/usecase/identity"
	"github.com/kinstall/kinstall/internal/usecase/nodes"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/crypto"
	"github.com/kinstall/kinstall/pkg/platform/httpx"
	"github.com/kinstall/kinstall/pkg/platform/probes"
)

type Dependencies struct {
	Identity   *identity.Service
	Assets     *assets.Service
	Config     *config.Service
	Delivery   *delivery.Service
	Deploy     *deploy.Service
	Foundation *foundation.Service
	Nodes      *nodes.Service
	Gateway    *gateway.Service
	Codec      *crypto.EnvelopeCodec
	Tokens     *auth.TokenManager
	Probes     *probes.Registry
	GWSecret   []byte
	StaticFS   fs.FS
	Logger     *slog.Logger
}

type Server struct {
	d Dependencies
}

func NewRouter(deps Dependencies) http.Handler {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	s := &Server{d: deps}
	r := chi.NewRouter()
	r.Use(httpx.TraceMiddleware)
	r.Use(httpx.SecurityHeaders)
	r.Use(middleware.Recoverer)

	// Authentic Kubernetes & LiveOps Health Probes
	if s.d.Probes != nil {
		r.Get("/startupz", s.d.Probes.HandleStartupz)
		r.Get("/livez", s.d.Probes.HandleLivez)
		r.Get("/readyz", s.d.Probes.HandleReadyz)
		r.Get("/healthy", s.d.Probes.HandleLegacyHealthy)
	}

	// Public Authentication & Zero-Trust Outbound Node Enrollment / Heartbeat / Task Execution
	r.Post("/api/v1/iam/auth/login", s.handleLogin)
	r.Post("/api/v1/iam/auth/logout", s.handleLogout)
	r.Post("/api/v1/nodes/enroll", s.handleNodeEnroll)
	r.Post("/api/v1/nodes/{nodeId}/heartbeat", s.handleNodeHeartbeat)
	r.Post("/api/v1/nodes/{nodeId}/distributions/{distId}/chunks", s.handleNodeChunkAck)
	r.Get("/api/v1/nodes/{nodeId}/tasks/poll", s.handleNodePollTask)
	r.Post("/api/v1/nodes/{nodeId}/tasks/{taskId}/output", s.handleNodeTaskOutput)
	r.Post("/api/v1/nodes/{nodeId}/tasks/{taskId}/complete", s.handleNodeTaskComplete)
	r.Get("/api/v1/nodes/{nodeId}/artifacts/{sha256}", s.handleNodeFetchArtifactCAS)

	// Authenticated LiveOps v1 Control-Plane APIs & Dynamic Reverse Proxy (Default-Deny RBAC)
	r.Group(func(pr chi.Router) {
		pr.Use(auth.Authenticate(s.d.Tokens, s.d.GWSecret, s.d.Identity.ResolveScope, s.d.Identity.ResolveAppKey))

		pr.Get("/api/v1/iam/auth/me", s.handleMe)
		pr.Post("/api/v1/iam/auth/password", s.handleChangePassword)
		pr.Get("/api/v1/platform/overview", s.handlePlatformOverview)

		// Domain 1: LiveOps Dynamic Reverse Proxy Runtime (Authenticated + GCRA + Circuit Breaker + Telemetry)
		pr.HandleFunc("/proxy/{routeKey}", s.handleGatewayProxy)
		pr.HandleFunc("/proxy/{routeKey}/*", s.handleGatewayProxy)

		// Domain 2: IAM, AppCenter, RBAC, Dictionaries, ORC Risk Governance & Audit
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/tenants", s.handleListTenants)
		pr.With(auth.RequirePerm(auth.PermPlatformAdmin)).Post("/api/v1/iam/tenants", s.handleCreateTenant)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/apps", s.handleListApps)
		pr.With(auth.RequirePerm(auth.PermIAMAppAdmin)).Post("/api/v1/iam/apps", s.handleCreateApp)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/apps/keys", s.handleListAppKeys)
		pr.With(auth.RequirePerm(auth.PermIAMAppAdmin)).Post("/api/v1/iam/apps/keys/rotate", s.handleRotateAppKey)
		pr.With(auth.RequirePerm(auth.PermIAMAppAdmin)).Delete("/api/v1/iam/apps/keys/{keyId}", s.handleRevokeAppKey)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/projects", s.handleListProjects)
		pr.With(auth.RequirePerm(auth.PermIAMWrite)).Post("/api/v1/iam/projects", s.handleCreateProject)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/projects/{projectId}/roles", s.handleListProjectRoles)
		pr.With(auth.RequirePerm(auth.PermIAMWrite)).Put("/api/v1/iam/projects/{projectId}/roles/{roleId}/permissions", s.handleReplaceProjectRolePerms)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/users", s.handleListUsers)
		pr.With(auth.RequirePerm(auth.PermIAMWrite)).Post("/api/v1/iam/users", s.handleCreateUser)
		pr.With(auth.RequirePerm(auth.PermIAMWrite)).Post("/api/v1/iam/users/{userId}/unlock", s.handleUnlockUser)
		pr.With(auth.RequirePerm(auth.PermIAMWrite)).Put("/api/v1/iam/users/{userId}/roles", s.handleAssignUserRoles)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/roles", s.handleListRoles)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/permissions", s.handleListPermissions)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/route-policies", s.handleListRoutePolicies)
		pr.With(auth.RequirePerm(auth.PermIAMWrite)).Post("/api/v1/iam/route-policies", s.handleUpsertRoutePolicy)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/dictionaries", s.handleListDictionaries)
		pr.With(auth.RequirePerm(auth.PermIAMSysWrite)).Post("/api/v1/iam/dictionaries", s.handleUpsertDictionary)
		pr.With(auth.RequirePerm(auth.PermIAMSysWrite)).Delete("/api/v1/iam/dictionaries/{dictId}", s.handleDeleteDictionary)
		pr.With(auth.RequirePerm(auth.PermIAMRead)).Get("/api/v1/iam/orc/tickets", s.handleListORCTickets)
		pr.With(auth.RequirePerm(auth.PermIAMORC)).Post("/api/v1/iam/orc/tickets", s.handleCreateORCTicket)
		pr.With(auth.RequirePerm(auth.PermIAMWrite)).Post("/api/v1/iam/orc/tickets/{ticketId}/decide", s.handleDecideORCTicket)
		pr.With(auth.RequirePerm(auth.PermIAMORC)).Post("/api/v1/iam/orc/verify", s.handleVerifyORCTicket)
		pr.With(auth.RequirePerm(auth.PermIAMAuditRead)).Get("/api/v1/iam/audit/logs", s.handleListAuditLogs)
		pr.With(auth.RequirePerm(auth.PermIAMAuditVerify)).Post("/api/v1/iam/audit/verify", s.handleVerifyAuditChain)

		// Domain 3: Dynamic Meta-Model CMDB, Dual Topology, First-Class Hosts, Discovery & Dynamic Groups
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/models", s.handleListAssetModels)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Post("/api/v1/assets/models", s.handleCreateAssetModel)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/relation-types", s.handleListRelationTypes)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Delete("/api/v1/assets/relation-types/{relTypeId}", s.handleDeleteRelationType)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/instances", s.handleListAssetInstances)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Post("/api/v1/assets/instances", s.handleCreateAssetInstance)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/instances/{instanceId}", s.handleGetAssetInstance)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Put("/api/v1/assets/instances/{instanceId}", s.handleUpdateAssetInstance)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Delete("/api/v1/assets/instances/{instanceId}", s.handleCascadeDeleteInstance)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/topology", s.handleGetTopology)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Post("/api/v1/assets/edges", s.handleCreateAssetEdge)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Delete("/api/v1/assets/edges/{edgeId}", s.handleDeleteAssetEdge)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/models/{modelId}/export.xlsx", s.handleExportXLSX)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/models/{modelId}/template.xlsx", s.handleExportTemplateXLSX)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Post("/api/v1/assets/models/{modelId}/import.xlsx", s.handleImportXLSX)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/hosts", s.handleListCMDBHosts)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Post("/api/v1/assets/hosts", s.handleCreateCMDBHost)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Delete("/api/v1/assets/hosts/{hostId}", s.handleDeleteCMDBHost)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Put("/api/v1/assets/hosts/{hostId}/modules", s.handleBindHostModules)
		pr.With(auth.RequirePerm(auth.PermAssetsScan)).Post("/api/v1/assets/hosts/{hostId}/scan", s.handleScanCMDBHost)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/hosts/{hostId}/discovery", s.handleGetHostDiscovery)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/dynamic-groups", s.handleListDynamicGroups)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Post("/api/v1/assets/dynamic-groups", s.handleCreateDynamicGroup)
		pr.With(auth.RequirePerm(auth.PermAssetsWrite)).Delete("/api/v1/assets/dynamic-groups/{groupId}", s.handleDeleteDynamicGroup)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Post("/api/v1/assets/dynamic-groups/preview", s.handlePreviewDynamicGroup)
		pr.With(auth.RequirePerm(auth.PermAssetsRead)).Get("/api/v1/assets/statistics", s.handleAssetStatistics)

		// Domain 4: Unified Versioned Config & KMS Secret Center (5-Env, ETag Watch, Clone, Rollback, Params)
		pr.With(auth.RequirePerm(auth.PermConfigRead)).Get("/api/v1/config/configurations", s.handleListConfigs)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Post("/api/v1/config/configurations", s.handleCreateConfig)
		pr.With(auth.RequirePerm(auth.PermConfigRead)).Get("/api/v1/config/configurations/{cfgId}", s.handleGetConfig)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Put("/api/v1/config/configurations/{cfgId}", s.handleUpdateConfig)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Delete("/api/v1/config/configurations/{cfgId}", s.handleDeleteConfig)
		pr.With(auth.RequirePerm(auth.PermConfigRead)).Get("/api/v1/config/configurations/{cfgId}/history", s.handleListConfigHistory)
		pr.With(auth.RequirePerm(auth.PermConfigReveal)).Post("/api/v1/config/configurations/{cfgId}/reveal", s.handleRevealConfigSecret)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Post("/api/v1/config/configurations/{cfgId}/clone", s.handleCloneConfig)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Post("/api/v1/config/configurations/{cfgId}/rollback", s.handleRollbackConfig)
		pr.With(auth.RequirePerm(auth.PermConfigRead)).Get("/api/v1/config/watch/{cfgId}", s.handleWatchConfig)
		pr.With(auth.RequirePerm(auth.PermConfigRead)).Get("/api/v1/config/environments", s.handleListEnvs)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Post("/api/v1/config/environments", s.handleCreateEnv)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Put("/api/v1/config/environments/{envId}/members", s.handleUpdateEnvMembers)
		pr.With(auth.RequirePerm(auth.PermConfigRead)).Get("/api/v1/config/environments/{envId}/viewcheck", s.handleViewCheckEnv)
		pr.With(auth.RequirePerm(auth.PermConfigRead)).Get("/api/v1/config/parameters", s.handleListConfigParams)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Post("/api/v1/config/parameters", s.handleUpsertConfigParam)
		pr.With(auth.RequirePerm(auth.PermConfigWrite)).Delete("/api/v1/config/parameters/{paramId}", s.handleDeleteConfigParam)

		// Domain 5: IaC Model Orchestration, K8s Specs, 3-Level Merge, Cert Vault, Kitting & Batch/M1/M2/M3 Delivery
		if s.d.Delivery != nil {
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Get("/api/v1/delivery/iac-models", s.handleListIaCModels)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Post("/api/v1/delivery/iac-models", s.handleUpsertIaCModel)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Delete("/api/v1/delivery/iac-models/{iacModelId}", s.handleDeleteIaCModel)
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Get("/api/v1/delivery/specs", s.handleListServiceSpecs)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Post("/api/v1/delivery/specs", s.handleUpsertServiceSpec)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Delete("/api/v1/delivery/specs/{specId}", s.handleDeleteServiceSpec)
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Get("/api/v1/delivery/parameters/merged", s.handleMergedParameters)
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Get("/api/v1/delivery/certs", s.handleListCerts)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Post("/api/v1/delivery/certs", s.handleUploadCert)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Delete("/api/v1/delivery/certs/{certId}", s.handleDeleteCert)
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Get("/api/v1/delivery/kitting/rulesets", s.handleListKittingRulesets)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Post("/api/v1/delivery/kitting/rulesets", s.handleCreateKittingRuleset)
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Post("/api/v1/delivery/kitting/resolve", s.handleResolveKitting)
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Get("/api/v1/delivery/projects", s.handleListDeliveryProjects)
			pr.With(auth.RequirePerm(auth.PermDeliveryWrite)).Post("/api/v1/delivery/projects", s.handleCreateDeliveryProject)
			pr.With(auth.RequirePerm(auth.PermDeliveryRead)).Get("/api/v1/delivery/projects/{deliveryId}", s.handleGetDeliveryProject)
			pr.With(auth.RequirePerm(auth.PermDeliveryExec)).Post("/api/v1/delivery/projects/{deliveryId}/preflight", s.handlePreflightDeliveryProject)
			pr.With(auth.RequirePerm(auth.PermDeliveryExec)).Post("/api/v1/delivery/projects/{deliveryId}/start", s.handleStartDeliveryProject)
			pr.With(auth.RequirePerm(auth.PermDeliveryExec)).Post("/api/v1/delivery/projects/{deliveryId}/resume", s.handleResumeDeliveryProject)
			pr.With(auth.RequirePerm(auth.PermDeliveryExec)).Post("/api/v1/delivery/projects/{deliveryId}/cancel", s.handleCancelDeliveryProject)
			pr.With(auth.RequirePerm(auth.PermDeliveryExec)).Post("/api/v1/delivery/projects/{deliveryId}/tasks/{taskId}/retry", s.handleRetryDeliveryTask)
		}

		// Domain 6: Explicit Kahn DAG App Deploy, Models, Groups, SSE Timeline & Cloud Stacks
		pr.With(auth.RequirePerm(auth.PermDeployJobRead)).Get("/api/v1/deploy/jobs", s.handleListDeployJobs)
		pr.With(auth.RequirePerm(auth.PermDeployJobSubmit)).Post("/api/v1/deploy/jobs", s.handleSubmitDeployJob)
		pr.With(auth.RequirePerm(auth.PermDeployJobRead)).Get("/api/v1/deploy/jobs/{jobId}", s.handleGetDeployJob)
		pr.With(auth.RequirePerm(auth.PermDeployJobCancel)).Post("/api/v1/deploy/jobs/{jobId}/cancel", s.handleCancelDeployJob)
		pr.With(auth.RequirePerm(auth.PermDeployJobSubmit)).Post("/api/v1/deploy/jobs/{jobId}/pause", s.handlePauseDeployJob)
		pr.With(auth.RequirePerm(auth.PermDeployJobSubmit)).Post("/api/v1/deploy/jobs/{jobId}/resume", s.handleResumeDeployJob)
		pr.With(auth.RequirePerm(auth.PermDeployJobSubmit)).Post("/api/v1/deploy/jobs/{jobId}/rollback", s.handleRollbackDeployJob)
		pr.With(auth.RequirePerm(auth.PermDeployJobObserve)).Get("/api/v1/deploy/jobs/{jobId}/events", s.handleDeployJobSSE)
		pr.With(auth.RequirePerm(auth.PermDeployJobRead)).Get("/api/v1/deploy/models", s.handleListDeployModels)
		pr.With(auth.RequirePerm(auth.PermDeployModelWrite)).Post("/api/v1/deploy/models", s.handleCreateDeployModel)
		pr.With(auth.RequirePerm(auth.PermDeployJobRead)).Get("/api/v1/deploy/groups", s.handleListDeployGroups)
		pr.With(auth.RequirePerm(auth.PermDeployModelWrite)).Post("/api/v1/deploy/groups", s.handleCreateDeployGroup)
		pr.With(auth.RequirePerm(auth.PermDeployJobSubmit)).Post("/api/v1/deploy/groups/{groupId}/run", s.handleRunDeployGroup)
		pr.With(auth.RequirePerm(auth.PermDeployJobRead)).Get("/api/v1/deploy/cloud-accounts", s.handleListCloudAccounts)
		pr.With(auth.RequirePerm(auth.PermDeployStackExec)).Post("/api/v1/deploy/cloud-accounts", s.handleCreateCloudAccount)
		pr.With(auth.RequirePerm(auth.PermDeployJobRead)).Get("/api/v1/deploy/stacks", s.handleListResourceStacks)
		pr.With(auth.RequirePerm(auth.PermDeployStackExec)).Post("/api/v1/deploy/stacks", s.handleCreateResourceStack)
		pr.With(auth.RequirePerm(auth.PermDeployStackExec)).Post("/api/v1/deploy/stacks/{stackId}/apply", s.handleApplyResourceStack)

		// Domain 7: BasicOM Ops Jobs, SoftStore CAS & Native Go OCI Image Engine
		if s.d.Foundation != nil {
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/scripts", s.handleListOpsScripts)
			pr.With(auth.RequirePerm(auth.PermFoundationWrite)).Post("/api/v1/foundation/scripts", s.handleCreateOpsScript)
			pr.With(auth.RequirePerm(auth.PermFoundationWrite)).Delete("/api/v1/foundation/scripts/{scriptId}", s.handleDeleteOpsScript)
			pr.With(auth.RequirePerm(auth.PermFoundationExec)).Post("/api/v1/foundation/basicom/run-script", s.handleRunBasicOMScript)
			pr.With(auth.RequirePerm(auth.PermFoundationExec)).Post("/api/v1/foundation/basicom/send-file", s.handleRunBasicOMTransfer)
			pr.With(auth.RequirePerm(auth.PermFoundationExec)).Post("/api/v1/foundation/probes/tcp", s.handleRunTCPProbe)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/basicom/jobs", s.handleListBasicOMJobs)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/basicom/jobs/{jobId}", s.handleGetBasicOMJob)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/basicom/stats", s.handleBasicOMMonthlyStats)
			pr.With(auth.RequirePerm(auth.PermFoundationWrite)).Post("/api/v1/foundation/artifacts/upload", s.handleUploadArtifactCAS)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/artifacts/{fileId}/download", s.handleDownloadArtifactCAS)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/artifacts/detailed", s.handleListArtifactsDetailed)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/artifacts/releases", s.handleListArtifactReleases)
			pr.With(auth.RequirePerm(auth.PermFoundationWrite)).Post("/api/v1/foundation/artifacts/{fileId}/verify-strict", s.handleVerifyArtifactFailClosed)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/oci/registries", s.handleListOCIRegistries)
			pr.With(auth.RequirePerm(auth.PermFoundationWrite)).Post("/api/v1/foundation/oci/registries", s.handleCreateOCIRegistry)
			pr.With(auth.RequirePerm(auth.PermFoundationRead)).Get("/api/v1/foundation/oci/jobs", s.handleListOCIJobs)
			pr.With(auth.RequirePerm(auth.PermFoundationOCI)).Post("/api/v1/foundation/oci/push", s.handleRunOCIPush)
		}

		// Domain 8: Zero-Trust Multi-Zone Nodes, Relays, Host Groups & Exec Tasks Fleet Admin
		pr.With(auth.RequirePerm(auth.PermNodesRead)).Get("/api/v1/nodes", s.handleListNodes)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/nodes/enroll-tokens", s.handleIssueEnrollToken)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/nodes/{nodeId}/rotate-credential", s.handleRotateNodeCred)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/nodes/{nodeId}/isolate", s.handleIsolateNode)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/nodes/{nodeId}/unisolate", s.handleUnisolateNode)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/nodes/{nodeId}/revoke", s.handleRevokeNode)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/nodes/distributions", s.handleCreateDistribution)
		pr.With(auth.RequirePerm(auth.PermNodesRead)).Get("/api/v1/exec/relays", s.handleListRelays)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/exec/relays", s.handleRegisterRelay)
		pr.With(auth.RequirePerm(auth.PermNodesRead)).Get("/api/v1/exec/host-groups", s.handleListHostGroups)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Post("/api/v1/exec/host-groups", s.handleCreateHostGroup)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Put("/api/v1/exec/host-groups/{groupId}/members", s.handleSetHostGroupMembers)
		pr.With(auth.RequirePerm(auth.PermNodesAdmin)).Delete("/api/v1/exec/host-groups/{groupId}", s.handleDeleteHostGroup)
		pr.With(auth.RequirePerm(auth.PermNodesRead)).Get("/api/v1/exec/tasks", s.handleListExecTasks)

		// Domain 1 Admin: Dynamic Gateway Routes, Batch Grant, Sandbox, Telemetry & Artifact Integrity
		pr.With(auth.RequirePerm(auth.PermGatewayRead)).Get("/api/v1/gateway/routers", s.handleListRouters)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Post("/api/v1/gateway/routers", s.handleCreateRouter)
		pr.With(auth.RequirePerm(auth.PermGatewayRead)).Get("/api/v1/gateway/routes", s.handleListRoutesDetailed)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Post("/api/v1/gateway/routes", s.handleCreateRoute)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Post("/api/v1/gateway/routes/{routeId}/set-default", s.handleSwitchDefaultRoute)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Put("/api/v1/gateway/routes/batch-grant", s.handleBatchGrantRoutes)
		pr.With(auth.RequirePerm(auth.PermGatewaySandbox)).Post("/api/v1/gateway/sandbox/test", s.handleGatewaySandboxTest)
		pr.With(auth.RequirePerm(auth.PermGatewayMonitor)).Get("/api/v1/gateway/telemetry", s.handleListGatewayTelemetry)
		pr.With(auth.RequirePerm(auth.PermGatewayMonitor)).Get("/api/v1/gateway/telemetry/logs", s.handleGatewayCallLogs)
		pr.With(auth.RequirePerm(auth.PermGatewayMonitor)).Get("/api/v1/gateway/telemetry/summary", s.handleGatewayMetricsSummary)
		pr.With(auth.RequirePerm(auth.PermGatewayMonitor)).Get("/api/v1/gateway/monitor-views", s.handleListMonitorViews)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Post("/api/v1/gateway/monitor-views", s.handleCreateMonitorView)
		pr.With(auth.RequirePerm(auth.PermGatewayRead)).Get("/api/v1/artifacts/files", s.handleListArtifactFiles)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Post("/api/v1/artifacts/files", s.handleCreateArtifactFile)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Post("/api/v1/artifacts/files/{fileId}/verify", s.handleVerifyArtifactFile)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Delete("/api/v1/artifacts/files/{fileId}", s.handleDeleteArtifactFile)
		pr.With(auth.RequirePerm(auth.PermGatewayWrite)).Post("/api/v1/artifacts/releases", s.handlePromoteArtifactRelease)
	})

	// Embedded KubeSphere-Inspired Vue 3 SPA Static Assets
	if s.d.StaticFS != nil {
		r.NotFound(s.serveSPA)
	}
	return r
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/proxy/") {
		httpx.WriteError(w, http.StatusNotFound, "API_NOT_FOUND", "接口路径不存在", nil)
		return
	}
	clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if clean == "" {
		clean = "index.html"
	}
	f, err := s.d.StaticFS.Open(clean)
	if err != nil {
		clean = "index.html"
		f, err = s.d.StaticFS.Open(clean)
		if err != nil {
			httpx.WriteError(w, http.StatusNotFound, "UI_NOT_BUILT", "前端静态资源未嵌入", nil)
			return
		}
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		_ = f.Close()
		clean = "index.html"
		f, err = s.d.StaticFS.Open(clean)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = f.Close() }()
	}
	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "read asset failed", http.StatusInternalServerError)
		return
	}
	if ct := mime.TypeByExtension(path.Ext(clean)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if clean == "index.html" {
		w.Header().Set("Cache-Control", "no-store")
	} else if strings.HasPrefix(clean, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func ctxScope(r *http.Request) (auth.TrustedContext, domain.Scope) {
	tc, _ := auth.FromContext(r.Context())
	return tc, domain.Scope{
		TenantID:  tc.TenantID,
		AppID:     tc.AppID,
		ProjectID: tc.ProjectID,
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeDomainErr(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	var ce *domain.CodedError
	code := "INTERNAL_ERROR"
	msg := err.Error()
	var details map[string]any
	if errors.As(err, &ce) {
		code = ce.Code
		msg = ce.Message
		if m, ok := ce.Details.(map[string]any); ok {
			details = m
		} else if ce.Details != nil {
			details = map[string]any{"detail": ce.Details}
		}
	}

	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, domain.ErrUnauthorized):
		status = http.StatusUnauthorized
	case errors.Is(err, domain.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, domain.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, domain.ErrValidation):
		status = http.StatusBadRequest
	case errors.Is(err, domain.ErrPreconditionRequired):
		status = http.StatusPreconditionRequired
	case errors.Is(err, domain.ErrVersionMismatch):
		status = http.StatusPreconditionFailed
	case errors.Is(err, domain.ErrRateLimited):
		status = http.StatusTooManyRequests
	case errors.Is(err, domain.ErrCursorReset):
		status = http.StatusGone
	case errors.Is(err, domain.ErrAlreadyExists),
		errors.Is(err, domain.ErrIdempotencyConflict),
		errors.Is(err, domain.ErrStateConflict),
		errors.Is(err, domain.ErrReferenceInUse),
		errors.Is(err, domain.ErrSnapshotRequired),
		errors.Is(err, domain.ErrReceiptConflict),
		errors.Is(err, domain.ErrStaleLease):
		status = http.StatusConflict
	}
	httpx.WriteError(w, status, code, msg, details)
}

func (s *Server) handlePlatformOverview(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	tenants, _ := s.d.Identity.ListTenants(r.Context())
	apps, _ := s.d.Identity.ListApps(r.Context(), scope.TenantID)
	projects, _ := s.d.Identity.ListProjects(r.Context(), scope)
	users, _ := s.d.Identity.ListUsers(r.Context(), scope.TenantID)
	allNodes, _ := s.d.Nodes.ListNodesDetailed(r.Context(), domain.Scope{TenantID: scope.TenantID})
	relays, _ := s.d.Nodes.ListRelays(r.Context(), domain.Scope{TenantID: scope.TenantID})
	models, _ := s.d.Assets.ListModels(r.Context(), scope)
	instances, _ := s.d.Assets.ListInstances(r.Context(), scope, "", "")
	hosts, _ := s.d.Assets.ListHosts(r.Context(), scope, "")
	configs, _ := s.d.Config.ListConfigurations(r.Context(), scope, "")
	envs, _ := s.d.Config.ListEnvironments(r.Context(), scope, "")
	jobs, _ := s.d.Deploy.ListJobs(r.Context(), scope, "", 20)
	routers, routeVer, _ := s.d.Gateway.ListRouters(r.Context(), scope)
	routes, _, _ := s.d.Gateway.ListRoutesDetailed(r.Context(), scope, "")
	auditRes, _ := s.d.Identity.VerifyAuditChain(r.Context())
	orcTickets, _ := s.d.Identity.ListORCTickets(r.Context(), scope.TenantID, "")

	var deliveryCount, expiringCerts, scriptsCount, artifactsCount, basicOMCount int
	if s.d.Delivery != nil {
		if dps, err := s.d.Delivery.ListDeliveryProjects(r.Context(), scope); err == nil {
			deliveryCount = len(dps)
		}
		if certs, err := s.d.Delivery.ListCerts(r.Context(), scope, 180); err == nil {
			expiringCerts = len(certs)
		}
	}
	if s.d.Foundation != nil {
		if scrs, err := s.d.Foundation.ListOpsScripts(r.Context(), scope); err == nil {
			scriptsCount = len(scrs)
		}
		if arts, err := s.d.Foundation.ListArtifactFilesDetailed(r.Context(), scope); err == nil {
			artifactsCount = len(arts)
		}
		if bjobs, err := s.d.Foundation.ListBasicOMJobs(r.Context(), scope, 50); err == nil {
			basicOMCount = len(bjobs)
		}
	}

	onlineNodes := 0
	for _, n := range allNodes {
		if n.Status == domain.NodeOnline {
			onlineNodes++
		}
	}
	var probeSnap map[string]any
	if s.d.Probes != nil {
		probeSnap = s.d.Probes.Snapshot(r.Context())
	}

	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"context": tc,
		"probes":  probeSnap,
		"counts": map[string]any{
			"tenants":          len(tenants),
			"apps":             len(apps),
			"projects":         len(projects),
			"users":            len(users),
			"nodes":            len(allNodes),
			"nodesOnline":      onlineNodes,
			"relays":           len(relays),
			"cmdbModels":       len(models),
			"cmdbAssets":       len(instances),
			"cmdbHosts":        len(hosts),
			"configs":          len(configs),
			"envs":             len(envs),
			"jobs":             len(jobs),
			"routers":          len(routers),
			"routes":           len(routes),
			"orcTickets":       len(orcTickets),
			"deliveryProjects": deliveryCount,
			"expiringCerts":    expiringCerts,
			"opsScripts":       scriptsCount,
			"artifacts":        artifactsCount,
			"basicomJobs":      basicOMCount,
		},
		"routeVersion": routeVer,
		"auditChain":   auditRes,
		"recentJobs":   jobs,
		"serverTime":   time.Now().UTC().Format(time.RFC3339),
	})
}
