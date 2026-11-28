package httptransport

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/httpx"
)

// ============================================================================
// Extended Handlers for IAM Gov/ORC, CMDB Hosts/DynamicGroups, Config Params/Watch,
// Deploy Models/Groups/Stacks, Gateway Telemetry & Real Agent Execution Endpoints
// ============================================================================

// --- IAM Governance & ORC ---
func (s *Server) handleListPermissions(w http.ResponseWriter, r *http.Request) {
	items, err := s.d.Identity.ListPermissions(r.Context())
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleListDictionaries(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Identity.ListDictionaries(r.Context(), scope.TenantID, r.URL.Query().Get("group"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleUpsertDictionary(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		DictGroup   string         `json:"dictGroup"`
		DictKey     string         `json:"dictKey"`
		DictValue   string         `json:"dictValue"`
		Description string         `json:"description"`
		Extra       map[string]any `json:"extra"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	d, err := s.d.Identity.UpsertDictionary(r.Context(), tc, scope.TenantID, req.DictGroup, req.DictKey, req.DictValue, req.Description, req.Extra)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, d)
}

func (s *Server) handleDeleteDictionary(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	if err := s.d.Identity.DeleteDictionary(r.Context(), tc, scope.TenantID, chi.URLParam(r, "dictId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListORCTickets(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Identity.ListORCTickets(r.Context(), scope.TenantID, r.URL.Query().Get("status"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateORCTicket(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		TicketNo    string `json:"ticketNo"`
		Title       string `json:"title"`
		TargetEnv   string `json:"targetEnv"`
		RiskLevel   string `json:"riskLevel"`
		WindowHours int    `json:"windowHours"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	hrs := req.WindowHours
	if hrs <= 0 || hrs > 720 {
		hrs = 24
	}
	now := s.d.Identity.Now()
	t, err := s.d.Identity.CreateORCTicket(r.Context(), tc, scope.TenantID, req.TicketNo, req.Title, req.TargetEnv, req.RiskLevel, now.Add(-5*time.Minute), now.Add(time.Duration(hrs)*time.Hour))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, t)
}

func (s *Server) handleDecideORCTicket(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		Approve      bool   `json:"approve"`
		RejectReason string `json:"rejectReason"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	t, err := s.d.Identity.DecideORCTicket(r.Context(), tc, scope.TenantID, chi.URLParam(r, "ticketId"), req.Approve, req.RejectReason)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, t)
}

func (s *Server) handleVerifyORCTicket(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	var req struct {
		TicketNo  string `json:"ticketNo"`
		TargetEnv string `json:"targetEnv"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, s.d.Identity.VerifyORCTicket(r.Context(), scope.TenantID, req.TicketNo, req.TargetEnv))
}

func (s *Server) handleUnlockUser(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	if err := s.d.Identity.UnlockUser(r.Context(), tc, scope.TenantID, chi.URLParam(r, "userId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"unlocked": true})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	tc, _ := ctxScope(r)
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	if err := s.d.Identity.ChangePassword(r.Context(), tc, req.OldPassword, req.NewPassword); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"changed": true})
}

func (s *Server) handleAssignUserRoles(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		RoleIDs []string `json:"roleIds"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	if err := s.d.Identity.AssignUserRoles(r.Context(), tc, scope.TenantID, chi.URLParam(r, "userId"), req.RoleIDs); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"assigned": true})
}

// --- CMDB First-Class Hosts, Whitelisted Scan, Dynamic Groups & Statistics ---
func (s *Server) handleListCMDBHosts(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Assets.ListHosts(r.Context(), scope, r.URL.Query().Get("keyword"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateCMDBHost(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		HostName       string         `json:"hostName"`
		InnerIP        string         `json:"innerIp"`
		OSArch         string         `json:"osArch"`
		OSInfo         string         `json:"osInfo"`
		CPUCores       int            `json:"cpuCores"`
		MemoryMB       int64          `json:"memoryMb"`
		DiskGB         int64          `json:"diskGb"`
		AgentID        string         `json:"agentId"`
		SecurityAreaID string         `json:"securityAreaId"`
		CustomAttrs    map[string]any `json:"customAttrs"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	h, err := s.d.Assets.CreateHost(r.Context(), tc, scope, domain.CMDBHost{
		HostName: req.HostName, InnerIP: req.InnerIP, OSArch: req.OSArch, OSInfo: req.OSInfo,
		CPUCores: req.CPUCores, MemoryMB: req.MemoryMB, DiskGB: req.DiskGB,
		AgentID: req.AgentID, SecurityAreaID: req.SecurityAreaID, CustomAttrs: req.CustomAttrs,
	})
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, h)
}

func (s *Server) handleDeleteCMDBHost(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	if err := s.d.Assets.DeleteHost(r.Context(), tc, scope, chi.URLParam(r, "hostId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleBindHostModules(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		ModuleIDs []string `json:"moduleIds"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	ids, err := s.d.Assets.SetHostModules(r.Context(), tc, scope, chi.URLParam(r, "hostId"), req.ModuleIDs)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"moduleIds": ids})
}

func (s *Server) handleScanCMDBHost(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		NodeID  string   `json:"nodeId"`
		Plugins []string `json:"plugins"`
	}
	if r.ContentLength > 0 {
		_, _ = httpx.DecodeStrictJSON(w, r, &req, 32<<10)
	}
	task, err := s.d.Assets.TriggerHostScan(r.Context(), tc, scope, chi.URLParam(r, "hostId"), req.NodeID, req.Plugins)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, task)
}

func (s *Server) handleGetHostDiscovery(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	hostID := chi.URLParam(r, "hostId")
	host, err := s.d.Assets.GetHost(r.Context(), scope, hostID)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	procs, _ := s.d.Assets.ListHostProcesses(r.Context(), scope, hostID)
	users, _ := s.d.Assets.ListHostSystemUsers(r.Context(), scope, hostID)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"host":        host,
		"processes":   procs,
		"systemUsers": users,
	})
}

func (s *Server) handleListDynamicGroups(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Assets.ListDynamicGroups(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateDynamicGroup(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		GroupName   string                    `json:"groupName"`
		TargetKind  string                    `json:"targetKind"`
		ModelID     string                    `json:"modelId"`
		Description string                    `json:"description"`
		Conditions  []domain.DynamicCondition `json:"conditions"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	g, err := s.d.Assets.CreateDynamicGroup(r.Context(), tc, scope, req.GroupName, req.TargetKind, req.ModelID, req.Description, req.Conditions)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, g)
}

func (s *Server) handleDeleteDynamicGroup(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if err := s.d.Assets.DeleteDynamicGroup(r.Context(), scope, chi.URLParam(r, "groupId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handlePreviewDynamicGroup(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	var req struct {
		Conditions []domain.DynamicCondition `json:"conditions"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	hosts, err := s.d.Assets.PreviewDynamicGroup(r.Context(), scope, req.Conditions)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, hosts, nil, len(hosts))
}

func (s *Server) handleAssetStatistics(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	stats, err := s.d.Assets.GetStatistics(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, stats)
}

// --- Config Parameters, Clone, Rollback & ETag Watch ---
func (s *Server) handleListConfigParams(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Config.ListParameters(r.Context(), scope, r.URL.Query().Get("env"), r.URL.Query().Get("level"), r.URL.Query().Get("serviceName"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleUpsertConfigParam(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		EnvTier     string `json:"envTier"`
		ParamLevel  string `json:"paramLevel"`
		ServiceName string `json:"serviceName"`
		ParamKey    string `json:"paramKey"`
		Value       string `json:"value"`
		Description string `json:"description"`
		IsSecret    bool   `json:"isSecret"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	p, err := s.d.Config.UpsertParameter(r.Context(), tc, scope, req.EnvTier, req.ParamLevel, req.ServiceName, req.ParamKey, req.Value, req.Description, req.IsSecret)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeleteConfigParam(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if err := s.d.Config.DeleteParameter(r.Context(), scope, chi.URLParam(r, "paramId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleCloneConfig(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		TargetName    string `json:"targetName"`
		TargetEnvTier string `json:"targetEnvTier"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	c, err := s.d.Config.CloneConfiguration(r.Context(), tc, scope, chi.URLParam(r, "cfgId"), req.TargetName, req.TargetEnvTier)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

func (s *Server) handleRollbackConfig(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		TargetVersion   int64 `json:"targetVersion"`
		ExpectedVersion int64 `json:"expectedVersion"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 32<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	c, err := s.d.Config.RollbackConfiguration(r.Context(), tc, scope, chi.URLParam(r, "cfgId"), req.TargetVersion, req.ExpectedVersion)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (s *Server) handleWatchConfig(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	timeoutSec := 0
	if raw := r.URL.Query().Get("timeoutSec"); raw != "" {
		timeoutSec, _ = strconv.Atoi(raw)
	}
	cfg, etag, changed, err := s.d.Config.WatchConfiguration(r.Context(), scope, chi.URLParam(r, "cfgId"), r.Header.Get("If-None-Match"), time.Duration(timeoutSec)*time.Second)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	if !changed {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, cfg)
}

// --- Deploy Models, DAG Groups, Pause/Resume/Rollback & Cloud Stacks ---
func (s *Server) handleListDeployModels(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Deploy.ListAppModels(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateDeployModel(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req domain.DeployAppModel
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	m, err := s.d.Deploy.CreateAppModel(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, m)
}

func (s *Server) handleListDeployGroups(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Deploy.ListModelGroups(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateDeployGroup(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req domain.DeployModelGroup
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	g, err := s.d.Deploy.CreateModelGroup(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, g)
}

func (s *Server) handleRunDeployGroup(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		Inputs map[string]any `json:"inputs"`
	}
	if r.ContentLength > 0 {
		_, _ = httpx.DecodeStrictJSON(w, r, &req, 128<<10)
	}
	out, err := s.d.Deploy.RunModelGroup(r.Context(), tc, scope, chi.URLParam(r, "groupId"), r.Header.Get("Idempotency-Key"), req.Inputs)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, out.Snapshot)
}

func (s *Server) handlePauseDeployJob(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	j, err := s.d.Deploy.PauseJob(r.Context(), tc, scope, chi.URLParam(r, "jobId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, j)
}

func (s *Server) handleResumeDeployJob(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	j, err := s.d.Deploy.ResumeJob(r.Context(), tc, scope, chi.URLParam(r, "jobId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, j)
}

func (s *Server) handleRollbackDeployJob(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	out, err := s.d.Deploy.RollbackJob(r.Context(), tc, scope, chi.URLParam(r, "jobId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, out.Snapshot)
}

func (s *Server) handleListCloudAccounts(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Deploy.ListCloudAccounts(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateCloudAccount(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		AccountName string `json:"accountName"`
		Provider    string `json:"provider"`
		Region      string `json:"region"`
		Endpoint    string `json:"endpoint"`
		Credentials string `json:"credentials"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	acc, err := s.d.Deploy.CreateCloudAccount(r.Context(), tc, scope, req.AccountName, req.Provider, req.Region, req.Endpoint, req.Credentials)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, acc)
}

func (s *Server) handleListResourceStacks(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Deploy.ListResourceStacks(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateResourceStack(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req domain.ResourceStack
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	st, err := s.d.Deploy.CreateResourceStack(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, st)
}

func (s *Server) handleApplyResourceStack(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	st, err := s.d.Deploy.ApplyResourceStack(r.Context(), tc, scope, chi.URLParam(r, "stackId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, st)
}

// --- Gateway Extended: Detailed Routes, Batch Grant, Call Logs, Metrics Summary & Monitor Views ---
func (s *Server) handleListRoutesDetailed(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, ver, err := s.d.Gateway.ListRoutesDetailed(r.Context(), scope, r.URL.Query().Get("routerId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"items":        items,
		"total":        len(items),
		"routeVersion": ver,
		"breakers":     s.d.Gateway.Breakers().ListSnapshots(time.Now().UTC()),
	})
}

func (s *Server) handleBatchGrantRoutes(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		RouteIDs    []string `json:"routeIds"`
		TargetAppID string   `json:"targetAppId"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	if err := s.d.Gateway.BatchGrantRoutes(r.Context(), tc, scope, req.RouteIDs, req.TargetAppID); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"granted": true})
}

func (s *Server) handleGatewayCallLogs(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	logs, err := s.d.Gateway.ListCallLogs(r.Context(), scope, r.URL.Query().Get("routeKey"), limit)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, logs, nil, len(logs))
}

func (s *Server) handleGatewayMetricsSummary(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	sum, err := s.d.Gateway.GetTelemetrySummary(r.Context(), scope, r.URL.Query().Get("routeKey"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sum)
}

func (s *Server) handleListMonitorViews(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Gateway.ListMonitorViews(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateMonitorView(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		ViewName string         `json:"viewName"`
		Layout   map[string]any `json:"layout"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	v, err := s.d.Gateway.CreateMonitorView(r.Context(), tc, scope, req.ViewName, req.Layout)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, v)
}

// --- Exec Relays, Host Groups & Zero-Trust Agent Outbound Task/Artifact Endpoints ---
func (s *Server) handleListRelays(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if r.URL.Query().Get("allApps") == "true" {
		scope.AppID = ""
	}
	items, err := s.d.Nodes.ListRelays(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleRegisterRelay(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req domain.ExecRelay
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	rl, err := s.d.Nodes.RegisterRelay(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rl)
}

func (s *Server) handleListHostGroups(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if r.URL.Query().Get("allApps") == "true" {
		scope.AppID = ""
	}
	items, err := s.d.Nodes.ListHostGroups(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateHostGroup(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		NodeIDs     []string `json:"nodeIds"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	g, err := s.d.Nodes.CreateHostGroup(r.Context(), tc, scope, req.Name, req.Description, req.NodeIDs)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, g)
}

func (s *Server) handleSetHostGroupMembers(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		NodeIDs []string `json:"nodeIds"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	if err := s.d.Nodes.SetHostGroupMembers(r.Context(), tc, scope, chi.URLParam(r, "groupId"), req.NodeIDs); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"updated": true})
}

func (s *Server) handleDeleteHostGroup(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if err := s.d.Nodes.DeleteHostGroup(r.Context(), scope, chi.URLParam(r, "groupId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListExecTasks(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if r.URL.Query().Get("allApps") == "true" {
		scope.AppID = ""
	}
	items, err := s.d.Nodes.ListExecTasks(r.Context(), scope, r.URL.Query().Get("nodeId"), 50)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

// Agent-Authenticated Outbound Endpoints (Zero Inbound Port to Host!)
func (s *Server) handleNodePollTask(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	node, err := s.d.Nodes.AuthenticateNode(r.Context(), nodeID, extractNodeBearer(r))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	task, err := s.d.Nodes.PollNextTask(r.Context(), node)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	if task == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"task": task})
}

func (s *Server) handleNodeTaskOutput(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	node, err := s.d.Nodes.AuthenticateNode(r.Context(), nodeID, extractNodeBearer(r))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	var req struct {
		Stream string `json:"stream"`
		Chunk  string `json:"chunk"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 128<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	if err := s.d.Nodes.AppendTaskLog(r.Context(), node, chi.URLParam(r, "taskId"), req.Stream, req.Chunk); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleNodeTaskComplete(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	node, err := s.d.Nodes.AuthenticateNode(r.Context(), nodeID, extractNodeBearer(r))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	var req struct {
		Status       string         `json:"status"`
		ExitCode     int            `json:"exitCode"`
		Outputs      map[string]any `json:"outputs"`
		OutputLog    string         `json:"outputLog"`
		ErrorMessage string         `json:"errorMessage"`
		DurationMs   int64          `json:"durationMs"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 1<<20); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	task, err := s.d.Nodes.CompleteTask(r.Context(), node, chi.URLParam(r, "taskId"), req.Status, req.ExitCode, req.Outputs, req.OutputLog, req.ErrorMessage, req.DurationMs)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, task)
}

func (s *Server) handleNodeFetchArtifactCAS(w http.ResponseWriter, r *http.Request) {
	nodeID := chi.URLParam(r, "nodeId")
	if _, err := s.d.Nodes.AuthenticateNode(r.Context(), nodeID, extractNodeBearer(r)); err != nil {
		writeDomainErr(w, err)
		return
	}
	sha := strings.TrimSpace(chi.URLParam(r, "sha256"))
	if s.d.Foundation == nil || s.d.Foundation.CAS() == nil {
		httpx.WriteError(w, http.StatusNotFound, "CAS_UNAVAILABLE", "制品存储未启用", nil)
		return
	}
	f, _, err := s.d.Foundation.CAS().Open(sha)
	if err != nil {
		httpx.WriteError(w, http.StatusNotFound, "ARTIFACT_NOT_FOUND", "CAS 制品对象不存在", nil)
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Artifact-SHA256", sha)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}
