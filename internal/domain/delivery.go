package domain

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ============================================================================
// Domain 5: IaC Model Orchestration, K8s Specs, 3-Level Params, Certs & M1/M2/M3 Delivery
// (LiveOps Next 03.5 & 04.4 Engine 3)
// ============================================================================

type DeliveryScheduleMode string

const (
	ScheduleBatch DeliveryScheduleMode = "BATCH"
	ScheduleM1    DeliveryScheduleMode = "M1"
	ScheduleM2    DeliveryScheduleMode = "M2"
	ScheduleM3    DeliveryScheduleMode = "M3"
)

func (m DeliveryScheduleMode) Valid() bool {
	return m == ScheduleBatch || m == ScheduleM1 || m == ScheduleM2 || m == ScheduleM3
}

type DeliveryStage string

const (
	StageDeploy      DeliveryStage = "DEPLOY"
	StageStartCheck  DeliveryStage = "START_CHECK"
	StageDialingTest DeliveryStage = "DIALING_TEST"
	StageDone        DeliveryStage = "DONE"
)

type IaCModel struct {
	TenantID      string         `json:"tenant_id"`
	AppID         string         `json:"app_id"`
	IaCModelID    string         `json:"iac_model_id"`
	ProjectID     string         `json:"project_id"`
	ModelName     string         `json:"model_name"`
	SourceKind    string         `json:"source_kind"` // iac_ros | terraform | appdeploy
	LatestVersion string         `json:"latest_version"`
	TemplateBody  string         `json:"template_body"`
	Schema        map[string]any `json:"schema"`
	Description   string         `json:"description"`
	Version       int64          `json:"version"`
	CreatedBy     string         `json:"created_by"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
}

// BumpIaCSemver increments vX.Y.Z with carry at 99 (LiveOps 03-配置环境与版本: v1.2.99 -> v1.3.0, max v99.99.99).
func BumpIaCSemver(cur string) (string, error) {
	s := strings.TrimPrefix(strings.TrimSpace(cur), "v")
	if s == "" {
		return "v1.0.0", nil
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return "", ValidationError("无效语义化版本号: " + cur)
	}
	maj, e1 := strconv.Atoi(parts[0])
	min, e2 := strconv.Atoi(parts[1])
	pat, e3 := strconv.Atoi(parts[2])
	if e1 != nil || e2 != nil || e3 != nil || maj < 0 || min < 0 || pat < 0 || maj > 99 || min > 99 || pat > 99 {
		return "", ValidationError("版本号段必须位于 0-99 范围内: " + cur)
	}
	pat++
	if pat > 99 {
		pat = 0
		min++
		if min > 99 {
			min = 0
			maj++
			if maj > 99 {
				return "", ValidationError("版本号已达上限 v99.99.99，无法继续递增")
			}
		}
	}
	return fmt.Sprintf("v%d.%d.%d", maj, min, pat), nil
}

// ValidateIaCTemplateBody ensures the template is valid JSON or safe YAML (zero unsafe deserialization).
func ValidateIaCTemplateBody(body string) error {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return ValidationError("IaC 模板内容不能为空")
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var tmp any
		if err := json.Unmarshal([]byte(trimmed), &tmp); err != nil {
			return ValidationError("JSON 模板语法错误: " + err.Error())
		}
		return nil
	}
	return ValidateYAMLDocument(trimmed, 32)
}

type ServiceSpec struct {
	TenantID      string    `json:"tenant_id"`
	AppID         string    `json:"app_id"`
	SpecID        string    `json:"spec_id"`
	ProjectID     string    `json:"project_id"`
	ServiceName   string    `json:"service_name"`
	TemplateMatch string    `json:"template_match"`
	ParamPrefix   string    `json:"param_prefix"`
	CPUApplyMilli int       `json:"cpu_apply_milli"`
	CPULimitMilli int       `json:"cpu_limit_milli"`
	MemApplyMi    int       `json:"mem_apply_mi"`
	MemLimitMi    int       `json:"mem_limit_mi"`
	Replicas      int       `json:"replicas"`
	UpdatedBy     string    `json:"updated_by"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (s ServiceSpec) Validate() error {
	if strings.TrimSpace(s.ServiceName) == "" || strings.TrimSpace(s.ParamPrefix) == "" {
		return ValidationError("服务名与参数前缀不能为空")
	}
	if s.CPUApplyMilli <= 0 || s.CPULimitMilli < s.CPUApplyMilli {
		return ValidationError(fmt.Sprintf("服务 %s 的 CPU 申请(%dm)/上限(%dm)配置不合法", s.ServiceName, s.CPUApplyMilli, s.CPULimitMilli))
	}
	if s.MemApplyMi <= 0 || s.MemLimitMi < s.MemApplyMi {
		return ValidationError(fmt.Sprintf("服务 %s 的内存申请(%dMi)/上限(%dMi)配置不合法", s.ServiceName, s.MemApplyMi, s.MemLimitMi))
	}
	if s.Replicas <= 0 {
		return ValidationError(fmt.Sprintf("服务 %s 的副本数必须大于 0", s.ServiceName))
	}
	return nil
}

// ParseCPUMilli normalizes K8s CPU quantities ("500m" -> 500, "2" -> 2000, "1.5" -> 1500).
func ParseCPUMilli(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if strings.HasSuffix(s, "m") {
		v, err := strconv.Atoi(strings.TrimSuffix(s, "m"))
		if err != nil || v <= 0 {
			return 0, ValidationError(fmt.Sprintf("无效 CPU 毫核规格: %q", raw))
		}
		return v, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f <= 0 {
		return 0, ValidationError(fmt.Sprintf("无效 CPU 核数规格: %q", raw))
	}
	return int(f * 1000), nil
}

// ParseMemMiB normalizes K8s memory quantities ("512Mi" -> 512, "2Gi" -> 2048).
func ParseMemMiB(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	switch {
	case strings.HasSuffix(s, "Gi"):
		v, err := strconv.Atoi(strings.TrimSuffix(s, "Gi"))
		if err != nil || v <= 0 {
			return 0, ValidationError(fmt.Sprintf("无效内存 Gi 规格: %q", raw))
		}
		return v * 1024, nil
	case strings.HasSuffix(s, "Mi"):
		v, err := strconv.Atoi(strings.TrimSuffix(s, "Mi"))
		if err != nil || v <= 0 {
			return 0, ValidationError(fmt.Sprintf("无效内存 Mi 规格: %q", raw))
		}
		return v, nil
	default:
		return 0, ValidationError(fmt.Sprintf("内存规格必须以 Mi 或 Gi 结尾: %q", raw))
	}
}

type ResolvedParam struct {
	Key        string `json:"key"`
	Value      string `json:"value"`
	Source     string `json:"source"` // SPEC | SERVICE | GLOBAL
	Secret     bool   `json:"secret"`
	Overridden bool   `json:"overridden"`
}

// ResolveEffectiveParams is the SINGLE AUTHORITATIVE 3-level merge engine (Spec > Service > Global)
// shared identically by preflight validation, preview UI, parameter freezing, and runtime execution (LiveOps 03.5 / LR).
func ResolveEffectiveParams(globalParams, serviceParams []ConfigParameter, specs []ServiceSpec, maskSecrets bool) ([]ResolvedParam, error) {
	byKey := make(map[string]ResolvedParam)
	apply := func(key, val, src string, isSecret bool) {
		if isSecret && maskSecrets {
			val = "***MASKED***"
		}
		_, existed := byKey[key]
		byKey[key] = ResolvedParam{
			Key:        key,
			Value:      val,
			Source:     src,
			Secret:     isSecret,
			Overridden: existed,
		}
	}
	// Layer 1 (lowest): Global parameters
	for _, p := range globalParams {
		apply(p.ParamKey, p.Value, "GLOBAL", p.IsSecret)
	}
	// Layer 2 (middle): Service parameters override Global
	for _, p := range serviceParams {
		apply(p.ParamKey, p.Value, "SERVICE", p.IsSecret)
	}
	// Layer 3 (highest): K8s ServiceSpec derived spec@%s* variables override both
	for _, sp := range specs {
		if err := sp.Validate(); err != nil {
			return nil, err
		}
		p := sp.ParamPrefix
		apply(fmt.Sprintf("spec@%sCPU", p), fmt.Sprintf("%dm", sp.CPUApplyMilli), "SPEC", false)
		apply(fmt.Sprintf("spec@%sCPULimit", p), fmt.Sprintf("%dm", sp.CPULimitMilli), "SPEC", false)
		apply(fmt.Sprintf("spec@%sMemory", p), fmt.Sprintf("%dMi", sp.MemApplyMi), "SPEC", false)
		apply(fmt.Sprintf("spec@%sMemoryLimit", p), fmt.Sprintf("%dMi", sp.MemLimitMi), "SPEC", false)
		apply(fmt.Sprintf("spec@%sReplicas", p), strconv.Itoa(sp.Replicas), "SPEC", false)
	}

	out := make([]ResolvedParam, 0, len(byKey))
	for _, v := range byKey {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

type CertParameter struct {
	TenantID      string    `json:"tenant_id"`
	AppID         string    `json:"app_id"`
	CertID        string    `json:"cert_id"`
	CertKey       string    `json:"cert_key"`
	CertCipher    string    `json:"-"`
	SubjectCN     string    `json:"subject_cn"`
	IssuerCN      string    `json:"issuer_cn"`
	SerialHex     string    `json:"serial_hex"`
	DNSNames      []string  `json:"dns_names"`
	NotBefore     time.Time `json:"not_before"`
	ExpiresAt     time.Time `json:"expires_at"`
	DaysRemaining int       `json:"days_remaining"`
	AlertLevel    string    `json:"alert_level"` // EXPIRED | CRITICAL | WARNING | OK
	SHA256Thumb   string    `json:"sha256_thumbprint"`
	UpdatedBy     string    `json:"updated_by"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func ComputeCertAlertLevel(expiresAt, now time.Time) (int, string) {
	days := int(expiresAt.Sub(now).Hours() / 24)
	switch {
	case days < 0:
		return days, "EXPIRED"
	case days <= 30:
		return days, "CRITICAL"
	case days <= 180:
		return days, "WARNING"
	default:
		return days, "OK"
	}
}

type KittingRule struct {
	RuleName    string `json:"rule_name"`
	ArtifactKey string `json:"artifact_key"`
	PathPattern string `json:"path_pattern"` // e.g. "{deploy_version}/{arch}/{pkg_name}"
	SplitRule   string `json:"split_rule"`   // optional arch/service split token
	TargetType  string `json:"target_type"`  // CAS_FILE | OCI_IMAGE
}

type KittingRuleset struct {
	TenantID    string        `json:"tenant_id"`
	AppID       string        `json:"app_id"`
	RulesetID   string        `json:"ruleset_id"`
	RulesetName string        `json:"ruleset_name"`
	Rules       []KittingRule `json:"rules"`
	Description string        `json:"description"`
	CreatedBy   string        `json:"created_by"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}

type KittingResolvedItem struct {
	RuleName     string `json:"rule_name"`
	ArtifactKey  string `json:"artifact_key"`
	RenderedPath string `json:"rendered_path"`
	TargetType   string `json:"target_type"`
	MatchedFile  string `json:"matched_file_id,omitempty"`
	Verified     bool   `json:"verified"`
}

type DeliveryTask struct {
	TenantID     string         `json:"tenant_id"`
	AppID        string         `json:"app_id"`
	DeliveryID   string         `json:"delivery_id"`
	TaskID       string         `json:"task_id"`
	ServiceName  string         `json:"service_name"`
	SeqOrder     int            `json:"seq_order"`
	BatchNo      int            `json:"batch_no"`
	PauseAfter   bool           `json:"pause_after"`
	Stage        DeliveryStage  `json:"stage"`  // DEPLOY | START_CHECK | DIALING_TEST | DONE
	Status       string         `json:"status"` // PENDING | RUNNING | POLLING | PAUSED | SUCCEEDED | FAILED | CANCELLED
	TargetNodeID string         `json:"target_node_id"`
	DeployJobID  string         `json:"deploy_job_id,omitempty"`
	DialingURL   string         `json:"dialing_url,omitempty"`
	StageResult  map[string]any `json:"stage_result"`
	ErrorMessage string         `json:"error_message,omitempty"`
	RetryCount   int            `json:"retry_count"`
	NextPollAt   *time.Time     `json:"next_poll_at,omitempty"`
	DeadlineAt   *time.Time     `json:"deadline_at,omitempty"`
	Version      int64          `json:"version"`
	StartedAt    *time.Time     `json:"started_at,omitempty"`
	FinishedAt   *time.Time     `json:"finished_at,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

type DeliveryPreflightResult struct {
	Passed         bool            `json:"passed"`
	CheckedAt      time.Time       `json:"checked_at"`
	ResolvedParams []ResolvedParam `json:"resolved_params"`
	ExpiringCerts  []string        `json:"expiring_certs"`
	Issues         []string        `json:"issues"`
}

type DeliveryProject struct {
	TenantID       string                   `json:"tenant_id"`
	AppID          string                   `json:"app_id"`
	DeliveryID     string                   `json:"delivery_id"`
	ProjectID      string                   `json:"project_id"`
	ReleaseName    string                   `json:"release_name"`
	ReleaseType    string                   `json:"release_type"` // DEPLOY | UPGRADE
	ReleaseVersion string                   `json:"release_version"`
	EnvTier        string                   `json:"env_tier"`      // dev | sit | uat | beta | prod
	ScheduleMode   DeliveryScheduleMode     `json:"schedule_mode"` // BATCH | M1 | M2 | M3
	Status         string                   `json:"status"`        // CREATED | PREPARING | DEPLOYING | PAUSED | SUCCEEDED | FAILED | CANCELLED
	ORCTicketNo    string                   `json:"orc_ticket_no,omitempty"`
	Wizard         map[string]any           `json:"wizard"`
	FrozenParams   []ResolvedParam          `json:"frozen_params"`
	Preflight      *DeliveryPreflightResult `json:"preflight,omitempty"`
	Tasks          []DeliveryTask           `json:"tasks,omitempty"`
	Version        int64                    `json:"version"`
	CreatedBy      string                   `json:"created_by"`
	StartedAt      *time.Time               `json:"started_at,omitempty"`
	FinishedAt     *time.Time               `json:"finished_at,omitempty"`
	CreatedAt      time.Time                `json:"created_at"`
	UpdatedAt      time.Time                `json:"updated_at"`
}

// NextDeliveryStage transitions DEPLOY -> START_CHECK -> DIALING_TEST -> DONE (M1 ends after DEPLOY).
func NextDeliveryStage(mode DeliveryScheduleMode, current DeliveryStage) DeliveryStage {
	if mode == ScheduleM1 {
		if current == StageDeploy {
			return StageDone
		}
		return StageDone
	}
	switch current {
	case StageDeploy:
		return StageStartCheck
	case StageStartCheck:
		return StageDialingTest
	default:
		return StageDone
	}
}

// ReduceDeliveryProjectStatus computes the deterministic aggregate state of a DeliveryProject from its service tasks.
func ReduceDeliveryProjectStatus(tasks []DeliveryTask) string {
	if len(tasks) == 0 {
		return "CREATED"
	}
	var pending, running, paused, succeeded, failed, cancelled int
	for _, t := range tasks {
		switch t.Status {
		case "PENDING":
			pending++
		case "RUNNING", "POLLING":
			running++
		case "PAUSED":
			paused++
		case "SUCCEEDED":
			succeeded++
		case "FAILED":
			failed++
		case "CANCELLED":
			cancelled++
		}
	}
	if running > 0 {
		return "DEPLOYING"
	}
	if paused > 0 {
		return "PAUSED"
	}
	if failed > 0 && pending == 0 {
		return "FAILED"
	}
	if cancelled > 0 && pending == 0 && succeeded < len(tasks) {
		return "CANCELLED"
	}
	if succeeded == len(tasks) {
		return "SUCCEEDED"
	}
	if failed > 0 {
		return "FAILED"
	}
	return "DEPLOYING"
}
