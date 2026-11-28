package domain

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type TreeKind string

const (
	TreeBusiness TreeKind = "business"
	TreeResource TreeKind = "resource"
	TreeCustom   TreeKind = "custom"
)

func (k TreeKind) Valid() bool {
	return k == TreeBusiness || k == TreeResource || k == TreeCustom
}

func (k TreeKind) IsSingleParent() bool {
	return k == TreeBusiness || k == TreeResource
}

type ModelGroup struct {
	TenantID  string    `json:"tenant_id"`
	AppID     string    `json:"app_id"`
	GroupID   string    `json:"group_id"`
	Name      string    `json:"name"`
	SortOrder int       `json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
}

type ModelField struct {
	TenantID     string   `json:"tenant_id"`
	AppID        string   `json:"app_id"`
	ModelID      string   `json:"model_id"`
	FieldKey     string   `json:"field_key"`
	Name         string   `json:"name"`
	FieldType    string   `json:"field_type"` // string | number | boolean | enum | secret | json | date
	Required     bool     `json:"required"`
	IsUnique     bool     `json:"is_unique"`
	EnumValues   []string `json:"enum_values"`
	DefaultValue string   `json:"default_value"`
	SortOrder    int      `json:"sort_order"`
}

type AssetModel struct {
	TenantID      string       `json:"tenant_id"`
	AppID         string       `json:"app_id"`
	ModelID       string       `json:"model_id"`
	GroupID       string       `json:"group_id"`
	Code          string       `json:"code"`
	Name          string       `json:"name"`
	Icon          string       `json:"icon"`
	PositionX     float64      `json:"position_x"`
	PositionY     float64      `json:"position_y"`
	IsBuiltin     bool         `json:"is_builtin"`
	Description   string       `json:"description"`
	Fields        []ModelField `json:"fields,omitempty"`
	InstanceCount int          `json:"instance_count"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

type RelationType struct {
	TenantID      string    `json:"tenant_id"`
	AppID         string    `json:"app_id"`
	RelTypeID     string    `json:"rel_type_id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	SourceModelID string    `json:"source_model_id"`
	TargetModelID string    `json:"target_model_id"`
	Cardinality   string    `json:"cardinality"` // 1:N | N:N
	CreatedAt     time.Time `json:"created_at"`
}

type AssetInstance struct {
	TenantID   string         `json:"tenant_id"`
	AppID      string         `json:"app_id"`
	InstanceID string         `json:"instance_id"`
	ModelID    string         `json:"model_id"`
	ModelCode  string         `json:"model_code,omitempty"`
	ModelName  string         `json:"model_name,omitempty"`
	Name       string         `json:"name"`
	UniqueKey  string         `json:"unique_key"`
	Status     string         `json:"status"` // ACTIVE | MAINTENANCE | RETIRED
	Attrs      map[string]any `json:"attrs"`
	Version    int64          `json:"version"`
	CreatedBy  string         `json:"created_by"`
	UpdatedBy  string         `json:"updated_by"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

type AssetEdge struct {
	TenantID  string         `json:"tenant_id"`
	AppID     string         `json:"app_id"`
	EdgeID    string         `json:"edge_id"`
	TreeKind  TreeKind       `json:"tree_kind"`
	RelTypeID string         `json:"rel_type_id"`
	SourceID  string         `json:"source_id"`
	TargetID  string         `json:"target_id"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

type DeleteOperation struct {
	TenantID       string    `json:"tenant_id"`
	AppID          string    `json:"app_id"`
	OpID           string    `json:"op_id"`
	RootInstanceID string    `json:"root_instance_id"`
	State          string    `json:"state"` // RUNNING | COMPLETED | FAILED
	TotalItems     int       `json:"total_items"`
	DeletedItems   int       `json:"deleted_items"`
	ErrorMessage   string    `json:"error_message,omitempty"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type TopologyGraph struct {
	TreeKind  TreeKind        `json:"tree_kind"`
	Instances []AssetInstance `json:"instances"`
	Edges     []AssetEdge     `json:"edges"`
}

// First-class CMDB Host, Module Binding, Process, SystemUser & DynamicGroup (LiveOps 03.3)
var hostNameRegex = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

// Whitelisted read-only CMDB collector plugins (LR-12: zero arbitrary scripts in CMDB).
var AllowedCollectorPlugins = []string{
	"os_info",
	"cpu_info",
	"mem_info",
	"disk_info",
	"process_scan",
	"os_users",
}

type CMDBHost struct {
	TenantID       string         `json:"tenant_id"`
	AppID          string         `json:"app_id"`
	HostID         string         `json:"host_id"`
	ProjectID      string         `json:"project_id"`
	HostName       string         `json:"host_name"`
	InnerIP        string         `json:"inner_ip"`
	OSArch         string         `json:"os_arch"`
	OSInfo         string         `json:"os_info"`
	KernelVersion  string         `json:"kernel_version"`
	CPUCores       int            `json:"cpu_cores"`
	MemoryMB       int64          `json:"memory_mb"`
	DiskGB         int64          `json:"disk_gb"`
	AgentID        string         `json:"agent_id"`
	AgentOnline    bool           `json:"agent_online"`
	SecurityAreaID string         `json:"security_area_id"`
	ModuleIDs      []string       `json:"module_ids"`
	CustomAttrs    map[string]any `json:"custom_attrs"`
	Version        int64          `json:"version"`
	LastScannedAt  *time.Time     `json:"last_scanned_at,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

type CMDBProcessTemplate struct {
	TenantID     string    `json:"tenant_id"`
	AppID        string    `json:"app_id"`
	ProcessID    string    `json:"process_id"`
	ProcName     string    `json:"proc_name"`
	MatchPattern string    `json:"match_pattern"`
	ListenPort   int       `json:"listen_port"`
	Protocol     string    `json:"protocol"`
	RunUser      string    `json:"run_user"`
	WorkPath     string    `json:"work_path"`
	CreatedAt    time.Time `json:"created_at"`
}

type CMDBHostProcess struct {
	TenantID   string    `json:"tenant_id"`
	AppID      string    `json:"app_id"`
	HostID     string    `json:"host_id"`
	ProcName   string    `json:"proc_name"`
	PID        int       `json:"pid"`
	ListenPort int       `json:"listen_port"`
	RunUser    string    `json:"run_user"`
	CmdLine    string    `json:"cmd_line"`
	Status     string    `json:"status"`
	ScannedAt  time.Time `json:"scanned_at"`
}

type CMDBSystemUser struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	HostID      string    `json:"host_id"`
	OSUsername  string    `json:"os_username"`
	UID         int       `json:"uid"`
	GID         int       `json:"gid"`
	HomeDir     string    `json:"home_dir"`
	Shell       string    `json:"shell"`
	AccountKind string    `json:"account_kind"`
	ScannedAt   time.Time `json:"scanned_at"`
}

type DynamicCondition struct {
	Field    string `json:"field"`    // host_name | inner_ip | os_arch | os_info | cpu_cores | memory_mb | disk_gb | agent_online | custom.<key>
	Operator string `json:"operator"` // eq | neq | contains | in | gte | lte
	Value    string `json:"value"`
}

type DynamicGroup struct {
	TenantID    string             `json:"tenant_id"`
	AppID       string             `json:"app_id"`
	GroupID     string             `json:"group_id"`
	GroupName   string             `json:"group_name"`
	TargetKind  string             `json:"target_kind"` // host | instance
	ModelID     string             `json:"model_id"`
	Conditions  []DynamicCondition `json:"conditions"`
	Description string             `json:"description"`
	CreatedBy   string             `json:"created_by"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
}

type AssetStatistics struct {
	TotalModels     int            `json:"total_models"`
	TotalInstances  int            `json:"total_instances"`
	TotalHosts      int            `json:"total_hosts"`
	OnlineHosts     int            `json:"online_hosts"`
	TotalCPU        int            `json:"total_cpu"`
	TotalMemoryMB   int64          `json:"total_memory_mb"`
	TotalDiskGB     int64          `json:"total_disk_gb"`
	ByModel         map[string]int `json:"by_model"`
	ByArch          map[string]int `json:"by_arch"`
	DynamicGroupCnt int            `json:"dynamic_group_count"`
}

// ValidateHostInput enforces LiveOps 03.3 hostname & IPv4 validation rules.
func ValidateHostInput(hostName, innerIP string) error {
	if !hostNameRegex.MatchString(strings.TrimSpace(hostName)) {
		return ValidationError("主机名仅允许字母、数字、点、下划线与连字符（1-128位）")
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(innerIP))
	if err != nil || !addr.Is4() {
		return ValidationError("内网 IP 必须是有效的 IPv4 地址")
	}
	return nil
}

// ValidateDynamicConditions checks allow-listed operators and field names (LiveOps 03.3 zero SQL/ES injection).
func ValidateDynamicConditions(conds []DynamicCondition) error {
	allowedOps := []string{"eq", "neq", "contains", "in", "gte", "lte"}
	allowedBuiltins := []string{"host_name", "inner_ip", "os_arch", "os_info", "cpu_cores", "memory_mb", "disk_gb", "agent_online", "security_area_id"}
	for _, c := range conds {
		if !slices.Contains(allowedOps, c.Operator) {
			return ValidationError(fmt.Sprintf("不支持的动态分组操作符 %q", c.Operator))
		}
		f := strings.TrimSpace(c.Field)
		if f == "" {
			return ValidationError("动态分组条件字段不能为空")
		}
		if !slices.Contains(allowedBuiltins, f) && !strings.HasPrefix(f, "custom.") {
			return ValidationError(fmt.Sprintf("动态分组字段 %q 不在允许白名单中", f))
		}
	}
	return nil
}

// MatchHostDynamicConditions evaluates conjunctive dynamic group rules against a CMDBHost.
func MatchHostDynamicConditions(h CMDBHost, conds []DynamicCondition) bool {
	for _, c := range conds {
		val := extractHostField(h, c.Field)
		if !evalDynamicOp(val, c.Operator, c.Value) {
			return false
		}
	}
	return true
}

func extractHostField(h CMDBHost, field string) string {
	switch field {
	case "host_name":
		return h.HostName
	case "inner_ip":
		return h.InnerIP
	case "os_arch":
		return h.OSArch
	case "os_info":
		return h.OSInfo
	case "cpu_cores":
		return strconv.Itoa(h.CPUCores)
	case "memory_mb":
		return strconv.FormatInt(h.MemoryMB, 10)
	case "disk_gb":
		return strconv.FormatInt(h.DiskGB, 10)
	case "agent_online":
		if h.AgentOnline {
			return "true"
		}
		return "false"
	case "security_area_id":
		return h.SecurityAreaID
	default:
		if strings.HasPrefix(field, "custom.") && h.CustomAttrs != nil {
			k := strings.TrimPrefix(field, "custom.")
			if v, ok := h.CustomAttrs[k]; ok && v != nil {
				return fmt.Sprint(v)
			}
		}
		return ""
	}
}

func evalDynamicOp(actual, op, expected string) bool {
	switch op {
	case "eq":
		return strings.EqualFold(actual, expected)
	case "neq":
		return !strings.EqualFold(actual, expected)
	case "contains":
		return strings.Contains(strings.ToLower(actual), strings.ToLower(expected))
	case "in":
		for _, item := range strings.Split(expected, ",") {
			if strings.EqualFold(strings.TrimSpace(item), actual) {
				return true
			}
		}
		return false
	case "gte":
		a, e1 := strconv.ParseFloat(actual, 64)
		b, e2 := strconv.ParseFloat(expected, 64)
		return e1 == nil && e2 == nil && a >= b
	case "lte":
		a, e1 := strconv.ParseFloat(actual, 64)
		b, e2 := strconv.ParseFloat(expected, 64)
		return e1 == nil && e2 == nil && a <= b
	default:
		return false
	}
}

// ValidateInstanceAttrs validates dynamic CMDB instance fields against model schema and returns unique field pairs.
func ValidateInstanceAttrs(fields []ModelField, attrs map[string]any) (map[string]any, map[string]string, error) {
	out := make(map[string]any, len(attrs))
	for k, v := range attrs {
		out[k] = v
	}
	uniques := make(map[string]string)
	for _, f := range fields {
		val, exists := out[f.FieldKey]
		if (!exists || val == nil || strings.TrimSpace(fmt.Sprint(val)) == "") && f.DefaultValue != "" {
			val = f.DefaultValue
			out[f.FieldKey] = val
			exists = true
		}
		strVal := ""
		if exists && val != nil {
			strVal = strings.TrimSpace(fmt.Sprint(val))
		}
		if f.Required && strVal == "" {
			return nil, nil, ValidationError(fmt.Sprintf("field %q (%s) is required", f.FieldKey, f.Name))
		}
		if strVal != "" && f.FieldType == "enum" && len(f.EnumValues) > 0 {
			if !slices.Contains(f.EnumValues, strVal) {
				return nil, nil, ValidationError(fmt.Sprintf("field %q value %q is not in allowed enum %v", f.FieldKey, strVal, f.EnumValues))
			}
		}
		if strVal != "" && f.FieldType == "number" {
			if _, err := strconv.ParseFloat(strVal, 64); err != nil {
				return nil, nil, ValidationError(fmt.Sprintf("field %q must be a valid number", f.FieldKey))
			}
		}
		if f.IsUnique && strVal != "" {
			uniques[f.FieldKey] = strVal
		}
	}
	return out, uniques, nil
}
