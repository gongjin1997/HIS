package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ============================================================================
// Domain 7: BasicOM Ops Jobs, SoftStore CAS & Native Go OCI Image Engine
// (LiveOps Next 03.7)
// ============================================================================

type OpsScript struct {
	TenantID     string           `json:"tenant_id"`
	AppID        string           `json:"app_id"`
	ScriptID     string           `json:"script_id"`
	ProjectID    string           `json:"project_id"`
	ScriptName   string           `json:"script_name"`
	Interpreter  string           `json:"interpreter"` // bash | sh | python3
	Content      string           `json:"content"`
	SHA256       string           `json:"sha256"`
	Ed25519Sig   string           `json:"ed25519_sig"`
	ParamsSchema []map[string]any `json:"params_schema"`
	Description  string           `json:"description"`
	Version      int64            `json:"version"`
	CreatedBy    string           `json:"created_by"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
}

type ScriptRiskRule struct {
	Code    string
	Pattern *regexp.Regexp
	Reason  string
}

var dangerousScriptRules = []ScriptRiskRule{
	{Code: "RISK_RM_ROOT", Pattern: regexp.MustCompile(`(?i)\brm\s+(-[a-zA-Z]*r[a-zA-Z]*f|-[a-zA-Z]*f[a-zA-Z]*r)\s+(/(\s|$|\*)|/\*)`), Reason: "禁止破坏性根目录删除指令 (rm -rf /)"},
	{Code: "RISK_MKFS", Pattern: regexp.MustCompile(`(?i)\bmkfs(\.[a-z0-9]+)?\b`), Reason: "禁止磁盘格式化指令 (mkfs)"},
	{Code: "RISK_DD_DEV", Pattern: regexp.MustCompile(`(?i)\bdd\b[^\n]*\bof=/dev/`), Reason: "禁止直接覆盖块设备 (dd of=/dev/)"},
	{Code: "RISK_FORK_BOMB", Pattern: regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}`), Reason: "检测到 Fork 炸弹模式"},
	{Code: "RISK_PIPE_SHELL", Pattern: regexp.MustCompile(`(?i)(curl|wget)[^\n]*\|\s*(ba)?sh\b`), Reason: "禁止远程下载并直接管道执行 Shell (curl|sh)"},
	{Code: "RISK_DEV_TCP", Pattern: regexp.MustCompile(`/dev/(tcp|udp)/`), Reason: "禁止 Bash /dev/tcp 反弹 Shell 或裸探测，请使用受控 TCP 探针"},
	{Code: "RISK_CHMOD_ROOT", Pattern: regexp.MustCompile(`(?i)\bchmod\s+(-R\s+)?777\s+/`), Reason: "禁止对系统根目录设置 777 全局可写权限"},
	{Code: "RISK_SHADOW_EXFIL", Pattern: regexp.MustCompile(`/etc/shadow`), Reason: "禁止在运维脚本中读取 /etc/shadow 凭据文件"},
}

// CheckScriptRiskPolicy performs static lexical safety screening before signing & storing an OpsScript (LiveOps 03.7 / LR-05).
func CheckScriptRiskPolicy(interpreter, content string) error {
	interp := strings.ToLower(strings.TrimSpace(interpreter))
	if interp != "bash" && interp != "sh" && interp != "python3" {
		return ValidationError("脚本解释器仅支持 bash、sh 或 python3")
	}
	if strings.TrimSpace(content) == "" {
		return ValidationError("脚本内容不能为空")
	}
	if len(content) > 512*1024 {
		return ValidationError("脚本文本大小超出 512KB 上限")
	}
	for _, rule := range dangerousScriptRules {
		if rule.Pattern.MatchString(content) {
			return NewError(ErrValidation, rule.Code, "脚本安全策略拦截："+rule.Reason, map[string]any{"rule": rule.Code})
		}
	}
	return nil
}

type BasicOMTarget struct {
	TenantID   string    `json:"tenant_id"`
	AppID      string    `json:"app_id"`
	JobID      string    `json:"job_id"`
	TargetID   string    `json:"target_id"`
	NodeID     string    `json:"node_id"`
	Hostname   string    `json:"hostname"`
	ExecTaskID string    `json:"exec_task_id"`
	Status     string    `json:"status"` // PENDING | RUNNING | SUCCEEDED | FAILED | CANCELLED
	ExitCode   int       `json:"exit_code"`
	OutputText string    `json:"output_text"`
	DurationMs int64     `json:"duration_ms"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type BasicOMJob struct {
	TenantID     string          `json:"tenant_id"`
	AppID        string          `json:"app_id"`
	JobID        string          `json:"job_id"`
	ProjectID    string          `json:"project_id"`
	JobName      string          `json:"job_name"`
	JobKind      string          `json:"job_kind"` // EXEC_SCRIPT | SEND_FILE | TCP_PROBE
	ScriptID     string          `json:"script_id,omitempty"`
	ArtifactID   string          `json:"artifact_id,omitempty"`
	Payload      map[string]any  `json:"payload"`
	ORCTicketNo  string          `json:"orc_ticket_no,omitempty"`
	Status       string          `json:"status"` // PENDING | RUNNING | SUCCEEDED | FAILED | PARTIAL
	TotalTargets int             `json:"total_targets"`
	SucceededCnt int             `json:"succeeded_cnt"`
	FailedCnt    int             `json:"failed_cnt"`
	Targets      []BasicOMTarget `json:"targets,omitempty"`
	CreatedBy    string          `json:"created_by"`
	StartedAt    *time.Time      `json:"started_at,omitempty"`
	FinishedAt   *time.Time      `json:"finished_at,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

type BasicOMMonthlyStat struct {
	Month     string `json:"month"` // YYYY-MM
	Total     int    `json:"total"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
}

type TCPProbeTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type TCPProbeOutcome struct {
	SourceNodeID string `json:"source_node_id"`
	TargetHost   string `json:"target_host"`
	TargetPort   int    `json:"target_port"`
	Status       string `json:"status"` // OK | CONN_REFUSED | TIMEOUT | DNS_ERR | BLOCKED
	LatencyMs    int64  `json:"latency_ms"`
	ErrorMessage string `json:"error_message,omitempty"`
}

type OCIRegistry struct {
	TenantID       string    `json:"tenant_id"`
	AppID          string    `json:"app_id"`
	RegistryID     string    `json:"registry_id"`
	Name           string    `json:"name"`
	RegistryURL    string    `json:"registry_url"`
	Username       string    `json:"username"`
	PasswordCipher string    `json:"-"`
	InsecureTLS    bool      `json:"insecure_tls"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type OCIPushJob struct {
	TenantID       string    `json:"tenant_id"`
	AppID          string    `json:"app_id"`
	OCIJobID       string    `json:"oci_job_id"`
	FileID         string    `json:"file_id"`
	SourceSHA256   string    `json:"source_sha256"`
	RegistryID     string    `json:"registry_id"`
	TargetImage    string    `json:"target_image"`
	ExpectedArch   string    `json:"expected_arch"` // amd64 | arm64
	DetectedArch   string    `json:"detected_arch"`
	DetectedOS     string    `json:"detected_os"`
	ManifestDigest string    `json:"manifest_digest"`
	LayerCount     int       `json:"layer_count"`
	DryRun         bool      `json:"dry_run"`
	Status         string    `json:"status"` // PENDING | RUNNING | SUCCEEDED | FAILED
	ErrorMessage   string    `json:"error_message,omitempty"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ComputeBasicOMMonthlyStats builds a contiguous 12-month series (zero-filled for empty months, LiveOps 06-软件制品与基础作业).
func ComputeBasicOMMonthlyStats(jobs []BasicOMJob, now time.Time) []BasicOMMonthlyStat {
	nowUTC := now.UTC()
	base := time.Date(nowUTC.Year(), nowUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	byMonth := make(map[string]*BasicOMMonthlyStat, 12)
	order := make([]string, 0, 12)
	for i := 11; i >= 0; i-- {
		k := base.AddDate(0, -i, 0).Format("2006-01")
		order = append(order, k)
		byMonth[k] = &BasicOMMonthlyStat{Month: k}
	}
	for _, j := range jobs {
		k := j.CreatedAt.UTC().Format("2006-01")
		if st, ok := byMonth[k]; ok {
			st.Total++
			switch j.Status {
			case "SUCCEEDED":
				st.Succeeded++
			case "FAILED", "PARTIAL":
				st.Failed++
			}
		}
	}
	out := make([]BasicOMMonthlyStat, 0, 12)
	for _, k := range order {
		out = append(out, *byMonth[k])
	}
	return out
}

// ValidatePOSIXEnvKey ensures structured Agent execve env keys strictly follow POSIX naming (LR-05).
var posixEnvKeyRegex = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

func ValidatePOSIXEnv(env map[string]string) error {
	for k := range env {
		if !posixEnvKeyRegex.MatchString(k) {
			return ValidationError(fmt.Sprintf("环境变量键 %q 非法，仅允许大写字母、数字与下划线且不能以数字开头", k))
		}
	}
	return nil
}
