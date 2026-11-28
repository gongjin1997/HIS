package domain

import "time"

type Tenant struct {
	TenantID    string    `json:"tenant_id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type App struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type AppKey struct {
	TenantID   string     `json:"tenant_id"`
	AppID      string     `json:"app_id"`
	KeyID      string     `json:"key_id"`
	KeyPrefix  string     `json:"key_prefix"`
	KeyHash    string     `json:"-"`
	Status     string     `json:"status"` // ACTIVE | ROTATING | REVOKED
	GraceUntil *time.Time `json:"grace_until,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type Project struct {
	TenantID          string    `json:"tenant_id"`
	AppID             string    `json:"app_id"`
	ProjectID         string    `json:"project_id"`
	Code              string    `json:"code"`
	Name              string    `json:"name"`
	Description       string    `json:"description"`
	PermissionVersion int64     `json:"permission_version"`
	Status            string    `json:"status"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type User struct {
	UserID         string     `json:"user_id"`
	TenantID       string     `json:"tenant_id"`
	Username       string     `json:"username"`
	DisplayName    string     `json:"display_name"`
	Email          string     `json:"email"`
	PasswordHash   string     `json:"-"`
	Status         string     `json:"status"` // ACTIVE | DISABLED
	FailedAttempts int        `json:"failed_attempts"`
	LockedUntil    *time.Time `json:"locked_until,omitempty"`
	LastLoginAt    *time.Time `json:"last_login_at,omitempty"`
	Roles          []string   `json:"roles,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type Role struct {
	RoleID      string    `json:"role_id"`
	TenantID    string    `json:"tenant_id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	ScopeLevel  string    `json:"scope_level"` // PLATFORM | WORKSPACE | PROJECT
	Description string    `json:"description"`
	IsBuiltin   bool      `json:"is_builtin"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Permission struct {
	PermCode    string `json:"perm_code"`
	Domain      string `json:"domain"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type ProjectRole struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	ProjectID   string    `json:"project_id"`
	RoleID      string    `json:"role_id"`
	RoleName    string    `json:"role_name"`
	Description string    `json:"description"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
}

type RoutePolicy struct {
	PolicyID     string    `json:"policy_id"`
	TenantID     string    `json:"tenant_id"`
	Method       string    `json:"method"`
	PathPattern  string    `json:"path_pattern"`
	RequiredPerm string    `json:"required_perm"`
	ScopeLevel   string    `json:"scope_level"`
	Enabled      bool      `json:"enabled"`
	Description  string    `json:"description"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type AuditLog struct {
	AuditID      string    `json:"audit_id"`
	Seq          int64     `json:"seq"`
	TenantID     string    `json:"tenant_id"`
	AppID        string    `json:"app_id"`
	ActorID      string    `json:"actor_id"`
	ActorName    string    `json:"actor_name"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Outcome      string    `json:"outcome"`
	RequestID    string    `json:"request_id"`
	SourceIP     string    `json:"source_ip"`
	DetailJSON   string    `json:"detail_json"`
	PrevHash     string    `json:"prev_hash"`
	Signature    string    `json:"signature"`
	CreatedAt    time.Time `json:"created_at"`
}

type Dictionary struct {
	TenantID    string         `json:"tenant_id"`
	DictID      string         `json:"dict_id"`
	DictGroup   string         `json:"dict_group"`
	DictKey     string         `json:"dict_key"`
	DictValue   string         `json:"dict_value"`
	Extra       map[string]any `json:"extra"`
	Description string         `json:"description"`
	UpdatedBy   string         `json:"updated_by"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

type ORCTicket struct {
	TenantID     string     `json:"tenant_id"`
	TicketID     string     `json:"ticket_id"`
	TicketNo     string     `json:"ticket_no"`
	Title        string     `json:"title"`
	TargetEnv    string     `json:"target_env"` // dev | sit | uat | beta | prod
	RiskLevel    string     `json:"risk_level"` // LOW | MEDIUM | HIGH
	Status       string     `json:"status"`     // PENDING | APPROVED | REJECTED | USED
	ValidFrom    time.Time  `json:"valid_from"`
	ValidUntil   time.Time  `json:"valid_until"`
	Requester    string     `json:"requester"`
	Approver     string     `json:"approver,omitempty"`
	ApprovedAt   *time.Time `json:"approved_at,omitempty"`
	RejectReason string     `json:"reject_reason,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type ORCCheckResult struct {
	Allowed      bool   `json:"allowed"`
	TicketNo     string `json:"ticket_no"`
	TargetEnv    string `json:"target_env"`
	RiskLevel    string `json:"risk_level"`
	Status       string `json:"status"`
	RejectReason string `json:"reject_reason,omitempty"`
}

// ValidateORCTicket deterministically validates whether an ORC change ticket authorizes a targetEnv change at now.
func ValidateORCTicket(t *ORCTicket, targetEnv string, now time.Time) ORCCheckResult {
	if t == nil {
		return ORCCheckResult{
			Allowed:      false,
			TargetEnv:    targetEnv,
			RejectReason: "未找到对应的 ORC 变更工单",
		}
	}
	res := ORCCheckResult{
		TicketNo:  t.TicketNo,
		TargetEnv: t.TargetEnv,
		RiskLevel: t.RiskLevel,
		Status:    t.Status,
	}
	if t.Status != "APPROVED" {
		res.RejectReason = "变更工单尚未审批通过（当前状态：" + t.Status + "）"
		return res
	}
	if targetEnv != "" && t.TargetEnv != "" && t.TargetEnv != targetEnv {
		res.RejectReason = "变更工单目标环境不匹配（工单为 " + t.TargetEnv + "，请求为 " + targetEnv + "）"
		return res
	}
	if now.Before(t.ValidFrom) {
		res.RejectReason = "当前时间尚未进入变更窗口"
		return res
	}
	if now.After(t.ValidUntil) {
		res.RejectReason = "当前时间已超出变更窗口有效期"
		return res
	}
	res.Allowed = true
	return res
}
