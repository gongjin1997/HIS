package delivery

import (
	"context"
	"fmt"
	"strings"

	"github.com/kinstall/kinstall/internal/adapter/store"
	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/crypto"
	"github.com/kinstall/kinstall/pkg/platform/safefs"
)

// Service implements LiveOps Domain 5: IaC Models, K8s Service Specs, 3-Level Param Merge,
// Encrypted X.509 Cert Vault, Kitting Path Engine & Batch/M1/M2/M3 Delivery Orchestration.
type Service struct {
	repo  *store.Repo
	codec *crypto.EnvelopeCodec
}

func New(repo *store.Repo, codec *crypto.EnvelopeCodec) *Service {
	return &Service{repo: repo, codec: codec}
}

func (s *Service) ListIaCModels(ctx context.Context, scope domain.Scope) ([]domain.IaCModel, error) {
	return s.repo.ListIaCModels(ctx, scope)
}

func (s *Service) UpsertIaCModel(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name, sourceKind, templateBody, desc string, schema map[string]any) (domain.IaCModel, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.IaCModel{}, domain.ValidationError("IaC 模型名称不能为空")
	}
	m, err := s.repo.UpsertIaCModel(ctx, scope, name, sourceKind, templateBody, desc, schema, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_IAC_MODEL_UPSERT", ResourceType: "iac_model", ResourceID: m.IaCModelID, RequestID: tc.TraceID,
		}, "delivery", 200, fmt.Sprintf("保存 IaC 模板 %s (%s)", m.ModelName, m.LatestVersion))
	}
	return m, err
}

func (s *Service) DeleteIaCModel(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, iacModelID string) error {
	err := s.repo.DeleteIaCModel(ctx, scope, iacModelID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_IAC_MODEL_DELETE", ResourceType: "iac_model", ResourceID: iacModelID, RequestID: tc.TraceID,
		}, "delivery", 200, "删除 IaC 模板 "+iacModelID)
	}
	return err
}

func (s *Service) ListServiceSpecs(ctx context.Context, scope domain.Scope, serviceName string) ([]domain.ServiceSpec, error) {
	return s.repo.ListServiceSpecs(ctx, scope, serviceName)
}

func (s *Service) UpsertServiceSpec(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, sp domain.ServiceSpec) (domain.ServiceSpec, error) {
	out, err := s.repo.UpsertServiceSpec(ctx, scope, sp, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_SPEC_UPSERT", ResourceType: "service_spec", ResourceID: out.SpecID, RequestID: tc.TraceID,
		}, "delivery", 200, fmt.Sprintf("维护 K8s 规格 %s (%dm/%dMi x%d)", out.ServiceName, out.CPUApplyMilli, out.MemApplyMi, out.Replicas))
	}
	return out, err
}

func (s *Service) DeleteServiceSpec(ctx context.Context, scope domain.Scope, specID string) error {
	return s.repo.DeleteServiceSpec(ctx, scope, specID)
}

// ResolveMergedParameters executes the SINGLE authoritative 3-level merge (Spec > Service > Global) (LiveOps 03.5).
func (s *Service) ResolveMergedParameters(ctx context.Context, scope domain.Scope, envTier, serviceName string, maskSecrets bool) ([]domain.ResolvedParam, error) {
	envTier = strings.ToLower(strings.TrimSpace(envTier))
	if envTier == "" {
		envTier = "prod"
	}
	globals, err := s.repo.ListConfigParameters(ctx, scope, envTier, "global", "", !maskSecrets)
	if err != nil {
		return nil, err
	}
	var services []domain.ConfigParameter
	if strings.TrimSpace(serviceName) != "" {
		services, err = s.repo.ListConfigParameters(ctx, scope, envTier, "service", serviceName, !maskSecrets)
		if err != nil {
			return nil, err
		}
	}
	specs, err := s.repo.ListServiceSpecs(ctx, scope, serviceName)
	if err != nil {
		return nil, err
	}
	return domain.ResolveEffectiveParams(globals, services, specs, maskSecrets)
}

// UploadCert parses an X.509 PEM certificate via Go stdlib crypto/x509 and seals it with KMS envelope encryption.
func (s *Service) UploadCert(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, certKey, pemBody string) (domain.CertParameter, error) {
	certKey = strings.TrimSpace(certKey)
	if certKey == "" || strings.TrimSpace(pemBody) == "" {
		return domain.CertParameter{}, domain.ValidationError("证书标识与 PEM 内容不能为空")
	}
	meta, err := crypto.ParseCertMetadata([]byte(pemBody), s.repo.Now())
	if err != nil {
		return domain.CertParameter{}, domain.ValidationError(err.Error())
	}
	cipher := ""
	if s.codec != nil {
		ct, serr := s.codec.Seal([]byte(pemBody), []byte(scope.TenantID+":"+scope.AppID+":cert:"+certKey))
		if serr != nil {
			return domain.CertParameter{}, serr
		}
		cipher = ct
	}
	rec := domain.CertParameter{
		CertKey:     certKey,
		CertCipher:  cipher,
		SubjectCN:   meta.SubjectCN,
		IssuerCN:    meta.IssuerCN,
		SerialHex:   meta.SerialHex,
		DNSNames:    meta.DNSNames,
		NotBefore:   meta.NotBefore,
		ExpiresAt:   meta.NotAfter,
		SHA256Thumb: meta.SHA256Thumb,
	}
	out, err := s.repo.UpsertCertParameter(ctx, scope, rec, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_CERT_UPLOAD", ResourceType: "cert_parameter", ResourceID: out.CertID, RequestID: tc.TraceID,
		}, "delivery", 201, fmt.Sprintf("上传 KMS 加密证书 %s (CN=%s, 剩余 %d 天)", out.CertKey, out.SubjectCN, out.DaysRemaining))
	}
	return out, err
}

func (s *Service) ListCerts(ctx context.Context, scope domain.Scope, expiringWithinDays int) ([]domain.CertParameter, error) {
	return s.repo.ListCertParameters(ctx, scope, expiringWithinDays)
}

func (s *Service) DeleteCert(ctx context.Context, scope domain.Scope, certID string) error {
	return s.repo.DeleteCertParameter(ctx, scope, certID)
}

func (s *Service) ListKittingRulesets(ctx context.Context, scope domain.Scope) ([]domain.KittingRuleset, error) {
	return s.repo.ListKittingRulesets(ctx, scope)
}

func (s *Service) CreateKittingRuleset(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name, desc string, rules []domain.KittingRule) (domain.KittingRuleset, error) {
	if strings.TrimSpace(name) == "" || len(rules) == 0 {
		return domain.KittingRuleset{}, domain.ValidationError("规则集名称和规则条目不能为空")
	}
	for _, rl := range rules {
		if strings.TrimSpace(rl.PathPattern) == "" {
			return domain.KittingRuleset{}, domain.ValidationError("齐套路径表达式不能为空")
		}
		// Validate path pattern template has no traversal tokens
		sample := strings.NewReplacer("{deploy_version}", "v1", "{arch}", "amd64", "{pkg_name}", "app", "{directory}", "bin").Replace(rl.PathPattern)
		if _, err := safefs.CleanRelative(sample); err != nil {
			return domain.KittingRuleset{}, domain.ValidationError("齐套路径规则包含非法路径穿越: " + err.Error())
		}
	}
	return s.repo.CreateKittingRuleset(ctx, scope, name, desc, rules, tc.SubjectID)
}

// ResolveKittingPlan renders all kitting paths safely via safefs.CleanRelative and matches against verified SoftStore CAS artifacts.
func (s *Service) ResolveKittingPlan(ctx context.Context, scope domain.Scope, rulesetID string, vars map[string]string) ([]domain.KittingResolvedItem, error) {
	sets, err := s.repo.ListKittingRulesets(ctx, scope)
	if err != nil {
		return nil, err
	}
	var target *domain.KittingRuleset
	for i := range sets {
		if sets[i].RulesetID == rulesetID {
			target = &sets[i]
			break
		}
	}
	if target == nil {
		return nil, domain.NotFoundError("齐套规则集不存在")
	}
	files, _ := s.repo.ListArtifactFilesDetailed(ctx, scope)
	out := make([]domain.KittingResolvedItem, 0, len(target.Rules))
	for _, rl := range target.Rules {
		rendered := rl.PathPattern
		for k, v := range vars {
			rendered = strings.ReplaceAll(rendered, "{"+k+"}", v)
		}
		clean, cerr := safefs.CleanRelative(rendered)
		if cerr != nil {
			return nil, domain.ValidationError(fmt.Sprintf("齐套规则 %q 渲染路径不安全: %v", rl.RuleName, cerr))
		}
		item := domain.KittingResolvedItem{
			RuleName:     rl.RuleName,
			ArtifactKey:  rl.ArtifactKey,
			RenderedPath: clean,
			TargetType:   rl.TargetType,
		}
		for _, f := range files {
			if strings.Contains(strings.ToLower(f.Filename), strings.ToLower(rl.ArtifactKey)) || strings.HasSuffix(clean, f.Filename) {
				item.MatchedFile = f.FileID
				item.Verified = f.VerificationStatus == "VERIFIED"
				break
			}
		}
		out = append(out, item)
	}
	return out, nil
}

type CreateDeliveryProjectInput struct {
	ReleaseName    string                      `json:"releaseName"`
	ReleaseType    string                      `json:"releaseType"`
	ReleaseVersion string                      `json:"releaseVersion"`
	EnvTier        string                      `json:"envTier"`
	ScheduleMode   domain.DeliveryScheduleMode `json:"scheduleMode"`
	ORCTicketNo    string                      `json:"orcTicketNo"`
	Wizard         map[string]any              `json:"wizard"`
	Services       []CreateDeliveryServiceItem `json:"services"`
}

type CreateDeliveryServiceItem struct {
	ServiceName  string `json:"serviceName"`
	BatchNo      int    `json:"batchNo"`
	PauseAfter   bool   `json:"pauseAfter"`
	TargetNodeID string `json:"targetNodeId"`
	DialingURL   string `json:"dialingUrl"`
}

func (s *Service) CreateDeliveryProject(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, in CreateDeliveryProjectInput) (domain.DeliveryProject, error) {
	in.ReleaseName = strings.TrimSpace(in.ReleaseName)
	in.ReleaseVersion = strings.TrimSpace(in.ReleaseVersion)
	if in.ReleaseName == "" || in.ReleaseVersion == "" {
		return domain.DeliveryProject{}, domain.ValidationError("交付名称与版本号不能为空")
	}
	if len(in.Services) == 0 {
		return domain.DeliveryProject{}, domain.ValidationError("交付单至少需要包含 1 个服务")
	}
	if in.EnvTier == "" {
		in.EnvTier = "prod"
	}
	if !domain.IsValidEnvTier(in.EnvTier) {
		return domain.DeliveryProject{}, domain.ValidationError("无效的目标环境标识")
	}
	if !in.ScheduleMode.Valid() {
		in.ScheduleMode = domain.ScheduleM2
	}
	tasks := make([]domain.DeliveryTask, 0, len(in.Services))
	for _, svc := range in.Services {
		if strings.TrimSpace(svc.ServiceName) == "" {
			return domain.DeliveryProject{}, domain.ValidationError("服务名称不能为空")
		}
		tasks = append(tasks, domain.DeliveryTask{
			ServiceName:  strings.TrimSpace(svc.ServiceName),
			BatchNo:      svc.BatchNo,
			PauseAfter:   svc.PauseAfter,
			TargetNodeID: strings.TrimSpace(svc.TargetNodeID),
			DialingURL:   strings.TrimSpace(svc.DialingURL),
		})
	}
	proj := domain.DeliveryProject{
		ReleaseName:    in.ReleaseName,
		ReleaseType:    in.ReleaseType,
		ReleaseVersion: in.ReleaseVersion,
		EnvTier:        in.EnvTier,
		ScheduleMode:   in.ScheduleMode,
		ORCTicketNo:    strings.TrimSpace(in.ORCTicketNo),
		Wizard:         in.Wizard,
		CreatedBy:      tc.SubjectID,
	}
	out, err := s.repo.CreateDeliveryProject(ctx, scope, proj, tasks)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_PROJECT_CREATE", ResourceType: "delivery_project", ResourceID: out.DeliveryID, RequestID: tc.TraceID,
		}, "delivery", 201, fmt.Sprintf("创建交付单 %s (%s, %s, %d 服务)", out.ReleaseName, out.ReleaseVersion, out.ScheduleMode, len(out.Tasks)))
	}
	return out, err
}

func (s *Service) ListDeliveryProjects(ctx context.Context, scope domain.Scope) ([]domain.DeliveryProject, error) {
	return s.repo.ListDeliveryProjects(ctx, scope)
}

func (s *Service) GetDeliveryProject(ctx context.Context, scope domain.Scope, deliveryID string) (domain.DeliveryProject, error) {
	return s.repo.GetDeliveryProject(ctx, scope, deliveryID)
}

// RunPreflight performs authoritative 3-level param merge, K8s spec bounds validation, and certificate expiry inspection.
func (s *Service) RunPreflight(ctx context.Context, scope domain.Scope, deliveryID string) (domain.DeliveryPreflightResult, error) {
	proj, err := s.repo.GetDeliveryProject(ctx, scope, deliveryID)
	if err != nil {
		return domain.DeliveryPreflightResult{}, err
	}
	res := domain.DeliveryPreflightResult{
		Passed:    true,
		CheckedAt: s.repo.Now(),
	}
	firstSvc := ""
	if len(proj.Tasks) > 0 {
		firstSvc = proj.Tasks[0].ServiceName
	}
	merged, err := s.ResolveMergedParameters(ctx, scope, proj.EnvTier, firstSvc, true)
	if err != nil {
		res.Passed = false
		res.Issues = append(res.Issues, "3 级参数与规格校验失败: "+err.Error())
	} else {
		res.ResolvedParams = merged
	}
	certs, _ := s.repo.ListCertParameters(ctx, scope, 180)
	for _, c := range certs {
		if c.AlertLevel == "EXPIRED" {
			res.Passed = false
			res.Issues = append(res.Issues, fmt.Sprintf("证书 %s (CN=%s) 已过期，阻断生产交付", c.CertKey, c.SubjectCN))
		}
		res.ExpiringCerts = append(res.ExpiringCerts, fmt.Sprintf("%s (%s, 剩余 %d 天)", c.CertKey, c.AlertLevel, c.DaysRemaining))
	}
	if proj.EnvTier == "prod" && proj.ORCTicketNo != "" {
		tk, terr := s.repo.GetORCTicketByNo(ctx, scope.TenantID, proj.ORCTicketNo)
		if terr != nil {
			res.Passed = false
			res.Issues = append(res.Issues, "ORC 变更工单 "+proj.ORCTicketNo+" 不存在")
		} else {
			chk := domain.ValidateORCTicket(tk, "prod", s.repo.Now())
			if !chk.Allowed {
				res.Passed = false
				res.Issues = append(res.Issues, "ORC 门禁校验未通过: "+chk.RejectReason)
			}
		}
	}
	_ = s.repo.SaveDeliveryPreflight(ctx, scope, deliveryID, res)
	return res, nil
}

// StartDeliveryProject freezes authoritative 3-level merged parameters and transitions the project to DEPLOYING.
func (s *Service) StartDeliveryProject(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, deliveryID, orcTicketNo string) (domain.DeliveryProject, error) {
	proj, err := s.repo.GetDeliveryProject(ctx, scope, deliveryID)
	if err != nil {
		return domain.DeliveryProject{}, err
	}
	ticketNo := strings.TrimSpace(orcTicketNo)
	if ticketNo == "" {
		ticketNo = proj.ORCTicketNo
	}
	if proj.EnvTier == "prod" && ticketNo != "" {
		tk, terr := s.repo.GetORCTicketByNo(ctx, scope.TenantID, ticketNo)
		if terr != nil {
			return domain.DeliveryProject{}, domain.NewError(domain.ErrVersionMismatch, "BIZ_ORC_REQUIRED", "指定的生产 ORC 变更工单不存在: "+ticketNo, nil)
		}
		chk := domain.ValidateORCTicket(tk, "prod", s.repo.Now())
		if !chk.Allowed {
			return domain.DeliveryProject{}, domain.NewError(domain.ErrVersionMismatch, "BIZ_ORC_REQUIRED", chk.RejectReason, chk)
		}
	}
	firstSvc := ""
	if len(proj.Tasks) > 0 {
		firstSvc = proj.Tasks[0].ServiceName
	}
	frozen, err := s.ResolveMergedParameters(ctx, scope, proj.EnvTier, firstSvc, true)
	if err != nil {
		return domain.DeliveryProject{}, err
	}
	out, err := s.repo.StartDeliveryProject(ctx, scope, deliveryID, ticketNo, frozen)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_PROJECT_START", ResourceType: "delivery_project", ResourceID: deliveryID, RequestID: tc.TraceID,
		}, "delivery", 200, fmt.Sprintf("冻结 %d 项 3 级参数并启动 %s 交付单 %s", len(frozen), out.ScheduleMode, out.ReleaseName))
	}
	return out, err
}

func (s *Service) ResumeDeliveryProject(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, deliveryID string) (domain.DeliveryProject, error) {
	out, err := s.repo.ResumeDeliveryProject(ctx, scope, deliveryID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_PROJECT_RESUME", ResourceType: "delivery_project", ResourceID: deliveryID, RequestID: tc.TraceID,
		}, "delivery", 200, "人工确认释放暂停断点并继续交付 "+out.ReleaseName)
	}
	return out, err
}

func (s *Service) CancelDeliveryProject(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, deliveryID string) (domain.DeliveryProject, error) {
	out, err := s.repo.CancelDeliveryProject(ctx, scope, deliveryID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_PROJECT_CANCEL", ResourceType: "delivery_project", ResourceID: deliveryID, RequestID: tc.TraceID,
		}, "delivery", 200, "取消交付单 "+out.ReleaseName)
	}
	return out, err
}

func (s *Service) RetryDeliveryTask(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, deliveryID, taskID string) (domain.DeliveryProject, error) {
	out, err := s.repo.RetryDeliveryTask(ctx, scope, deliveryID, taskID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DELIVERY_TASK_RETRY", ResourceType: "delivery_task", ResourceID: taskID, RequestID: tc.TraceID,
		}, "delivery", 200, "单服务重试 "+taskID)
	}
	return out, err
}
