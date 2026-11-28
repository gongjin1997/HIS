package httptransport

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/internal/usecase/delivery"
	"github.com/kinstall/kinstall/pkg/platform/httpx"
)

// ============================================================================
// Domain 5 HTTP Handlers: IaC Models, K8s Specs, 3-Level Params, Cert Vault, Kitting & M1/M2/M3 Delivery
// ============================================================================

func (s *Server) handleListIaCModels(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Delivery.ListIaCModels(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleUpsertIaCModel(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		ModelName    string         `json:"modelName"`
		SourceKind   string         `json:"sourceKind"`
		TemplateBody string         `json:"templateBody"`
		Description  string         `json:"description"`
		Schema       map[string]any `json:"schema"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 512<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	m, err := s.d.Delivery.UpsertIaCModel(r.Context(), tc, scope, req.ModelName, req.SourceKind, req.TemplateBody, req.Description, req.Schema)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteIaCModel(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	if err := s.d.Delivery.DeleteIaCModel(r.Context(), tc, scope, chi.URLParam(r, "iacModelId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListServiceSpecs(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Delivery.ListServiceSpecs(r.Context(), scope, r.URL.Query().Get("serviceName"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleUpsertServiceSpec(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		ServiceName   string `json:"serviceName"`
		TemplateMatch string `json:"templateMatch"`
		ParamPrefix   string `json:"paramPrefix"`
		CPUApplyMilli int    `json:"cpuApplyMilli"`
		CPULimitMilli int    `json:"cpuLimitMilli"`
		MemApplyMi    int    `json:"memApplyMi"`
		MemLimitMi    int    `json:"memLimitMi"`
		CPUApply      string `json:"cpuApply"`
		CPULimit      string `json:"cpuLimit"`
		MemApply      string `json:"memApply"`
		MemLimit      string `json:"memLimit"`
		Replicas      int    `json:"replicas"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	cpuApply, cpuLimit := req.CPUApplyMilli, req.CPULimitMilli
	if req.CPUApply != "" {
		v, err := domain.ParseCPUMilli(req.CPUApply)
		if err != nil {
			writeDomainErr(w, err)
			return
		}
		cpuApply = v
	}
	if req.CPULimit != "" {
		v, err := domain.ParseCPUMilli(req.CPULimit)
		if err != nil {
			writeDomainErr(w, err)
			return
		}
		cpuLimit = v
	}
	memApply, memLimit := req.MemApplyMi, req.MemLimitMi
	if req.MemApply != "" {
		v, err := domain.ParseMemMiB(req.MemApply)
		if err != nil {
			writeDomainErr(w, err)
			return
		}
		memApply = v
	}
	if req.MemLimit != "" {
		v, err := domain.ParseMemMiB(req.MemLimit)
		if err != nil {
			writeDomainErr(w, err)
			return
		}
		memLimit = v
	}
	sp, err := s.d.Delivery.UpsertServiceSpec(r.Context(), tc, scope, domain.ServiceSpec{
		ServiceName:   req.ServiceName,
		TemplateMatch: req.TemplateMatch,
		ParamPrefix:   req.ParamPrefix,
		CPUApplyMilli: cpuApply,
		CPULimitMilli: cpuLimit,
		MemApplyMi:    memApply,
		MemLimitMi:    memLimit,
		Replicas:      req.Replicas,
	})
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sp)
}

func (s *Server) handleDeleteServiceSpec(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if err := s.d.Delivery.DeleteServiceSpec(r.Context(), scope, chi.URLParam(r, "specId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleMergedParameters(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	envTier := r.URL.Query().Get("env")
	serviceName := r.URL.Query().Get("serviceName")
	params, err := s.d.Delivery.ResolveMergedParameters(r.Context(), scope, envTier, serviceName, true)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"env":         envTier,
		"serviceName": serviceName,
		"precedence":  []string{"SPEC", "SERVICE", "GLOBAL"},
		"parameters":  params,
	})
}

func (s *Server) handleListCerts(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	days := 0
	if raw := r.URL.Query().Get("expiringDays"); raw != "" {
		days, _ = strconv.Atoi(raw)
	}
	items, err := s.d.Delivery.ListCerts(r.Context(), scope, days)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleUploadCert(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		CertKey string `json:"certKey"`
		CertPEM string `json:"certPem"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	c, err := s.d.Delivery.UploadCert(r.Context(), tc, scope, req.CertKey, req.CertPEM)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, c)
}

func (s *Server) handleDeleteCert(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	if err := s.d.Delivery.DeleteCert(r.Context(), scope, chi.URLParam(r, "certId")); err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListKittingRulesets(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Delivery.ListKittingRulesets(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateKittingRuleset(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		RulesetName string               `json:"rulesetName"`
		Description string               `json:"description"`
		Rules       []domain.KittingRule `json:"rules"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 128<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	rs, err := s.d.Delivery.CreateKittingRuleset(r.Context(), tc, scope, req.RulesetName, req.Description, req.Rules)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, rs)
}

func (s *Server) handleResolveKitting(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	var req struct {
		RulesetID string            `json:"rulesetId"`
		Vars      map[string]string `json:"vars"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 64<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	items, err := s.d.Delivery.ResolveKittingPlan(r.Context(), scope, req.RulesetID, req.Vars)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleListDeliveryProjects(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	items, err := s.d.Delivery.ListDeliveryProjects(r.Context(), scope)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteList(w, items, nil, len(items))
}

func (s *Server) handleCreateDeliveryProject(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req delivery.CreateDeliveryProjectInput
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	proj, err := s.d.Delivery.CreateDeliveryProject(r.Context(), tc, scope, req)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, proj)
}

func (s *Server) handleGetDeliveryProject(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	proj, err := s.d.Delivery.GetDeliveryProject(r.Context(), scope, chi.URLParam(r, "deliveryId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proj)
}

func (s *Server) handlePreflightDeliveryProject(w http.ResponseWriter, r *http.Request) {
	_, scope := ctxScope(r)
	res, err := s.d.Delivery.RunPreflight(r.Context(), scope, chi.URLParam(r, "deliveryId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleStartDeliveryProject(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		ORCTicketNo string `json:"orcTicketNo"`
	}
	if r.ContentLength > 0 {
		_, _ = httpx.DecodeStrictJSON(w, r, &req, 32<<10)
	}
	proj, err := s.d.Delivery.StartDeliveryProject(r.Context(), tc, scope, chi.URLParam(r, "deliveryId"), req.ORCTicketNo)
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proj)
}

func (s *Server) handleResumeDeliveryProject(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	proj, err := s.d.Delivery.ResumeDeliveryProject(r.Context(), tc, scope, chi.URLParam(r, "deliveryId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proj)
}

func (s *Server) handleCancelDeliveryProject(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	proj, err := s.d.Delivery.CancelDeliveryProject(r.Context(), tc, scope, chi.URLParam(r, "deliveryId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proj)
}

func (s *Server) handleRetryDeliveryTask(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	proj, err := s.d.Delivery.RetryDeliveryTask(r.Context(), tc, scope, chi.URLParam(r, "deliveryId"), chi.URLParam(r, "taskId"))
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, proj)
}
