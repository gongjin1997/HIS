package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ValidConfigEnvTiers enforces LiveOps 03.4 five-environment physical isolation.
var ValidConfigEnvTiers = []string{"dev", "sit", "uat", "beta", "prod"}

func IsValidEnvTier(env string) bool {
	return slices.Contains(ValidConfigEnvTiers, strings.ToLower(strings.TrimSpace(env)))
}

type ConfigEntry struct {
	Key        string `json:"key"`
	Value      string `json:"value"`
	IsSecret   bool   `json:"is_secret"`
	Ciphertext string `json:"ciphertext,omitempty"` // v2:{ver}:{alg}:{nonce}:{ct} stored in DB; stripped from default API views
	Comment    string `json:"comment,omitempty"`
}

type Configuration struct {
	TenantID    string        `json:"tenant_id"`
	AppID       string        `json:"app_id"`
	CfgID       string        `json:"cfg_id"`
	ProjectID   string        `json:"project_id"`
	EnvTier     string        `json:"env_tier"` // dev | sit | uat | beta | prod
	Name        string        `json:"name"`
	Format      string        `json:"format"` // kv | yaml | json | properties
	ETag        string        `json:"etag"`
	Description string        `json:"description"`
	Entries     []ConfigEntry `json:"entries"`
	Version     int64         `json:"version"`
	Deleted     bool          `json:"deleted"`
	CreatedBy   string        `json:"created_by"`
	UpdatedBy   string        `json:"updated_by"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}

type ConfigSnapshot struct {
	TenantID      string        `json:"tenant_id"`
	AppID         string        `json:"app_id"`
	CfgID         string        `json:"cfg_id"`
	Version       int64         `json:"version"`
	Entries       []ConfigEntry `json:"entries"`
	ChangeSummary string        `json:"change_summary"`
	ChangedBy     string        `json:"changed_by"`
	CreatedAt     time.Time     `json:"created_at"`
}

// ConfigParameter stores authoritative Global or Service-level delivery parameters (LiveOps 03.4 / 03.5).
type ConfigParameter struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	ParamID     string    `json:"param_id"`
	ProjectID   string    `json:"project_id"`
	EnvTier     string    `json:"env_tier"`
	ParamLevel  string    `json:"param_level"` // global | service
	ServiceName string    `json:"service_name"`
	ParamKey    string    `json:"param_key"`
	Value       string    `json:"value"` // masked "***MASKED***" if secret
	Ciphertext  string    `json:"-"`
	IsSecret    bool      `json:"is_secret"`
	Description string    `json:"description"`
	Version     int64     `json:"version"`
	UpdatedBy   string    `json:"updated_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type EnvMember struct {
	CfgID      string `json:"cfg_id"`
	CfgName    string `json:"cfg_name,omitempty"`
	CfgVersion int64  `json:"cfg_version,omitempty"`
	Priority   int    `json:"priority"`
}

type Environment struct {
	TenantID    string      `json:"tenant_id"`
	AppID       string      `json:"app_id"`
	EnvID       string      `json:"env_id"`
	ProjectID   string      `json:"project_id"`
	Code        string      `json:"code"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Version     int64       `json:"version"`
	Members     []EnvMember `json:"members"`
	CreatedBy   string      `json:"created_by"`
	UpdatedBy   string      `json:"updated_by"`
	CreatedAt   time.Time   `json:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at"`
}

type EnvHistory struct {
	TenantID  string      `json:"tenant_id"`
	AppID     string      `json:"app_id"`
	EnvID     string      `json:"env_id"`
	Version   int64       `json:"version"`
	Members   []EnvMember `json:"members"`
	ChangedBy string      `json:"changed_by"`
	CreatedAt time.Time   `json:"created_at"`
}

type EnvConflict struct {
	Key             string   `json:"key"`
	Sources         []string `json:"sources"`
	EffectiveSource string   `json:"effective_source"`
}

type EnvViewCheck struct {
	EnvID     string            `json:"env_id"`
	Version   int64             `json:"version"`
	Merged    map[string]string `json:"merged"`
	Conflicts []EnvConflict     `json:"conflicts"`
}

// ComputeCanonicalETag computes a deterministic SHA-256 ETag over sorted config entries (LiveOps 03.4).
func ComputeCanonicalETag(entries []ConfigEntry) string {
	cp := make([]ConfigEntry, len(entries))
	copy(cp, entries)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Key < cp[j].Key })
	h := sha256.New()
	for _, e := range cp {
		val := e.Value
		if e.IsSecret && e.Ciphertext != "" {
			val = e.Ciphertext
		}
		h.Write([]byte(e.Key))
		h.Write([]byte("="))
		h.Write([]byte(val))
		h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ValidateYAMLDocument validates YAML syntax and enforces nesting depth <= maxDepth (anti Billion-Laughs DoS).
func ValidateYAMLDocument(raw string, maxDepth int) error {
	if maxDepth <= 0 {
		maxDepth = 32
	}
	var root yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &root); err != nil {
		return ValidationError("YAML 语法校验失败: " + err.Error())
	}
	if err := checkYAMLNodeDepth(&root, 0, maxDepth); err != nil {
		return err
	}
	return nil
}

func checkYAMLNodeDepth(n *yaml.Node, depth, maxDepth int) error {
	if n == nil {
		return nil
	}
	if depth > maxDepth {
		return ValidationError("YAML 嵌套深度超出安全上限（32层）")
	}
	if n.Kind == yaml.AliasNode {
		return ValidationError("为防止 YAML 锚点放大攻击，禁止使用别名引用")
	}
	for _, ch := range n.Content {
		if err := checkYAMLNodeDepth(ch, depth+1, maxDepth); err != nil {
			return err
		}
	}
	return nil
}

// ComputeEnvViewCheck deterministically merges ordered configuration members (higher priority overrides lower)
// and detects colliding keys across configs without exposing sealed secret plaintexts.
func ComputeEnvViewCheck(env Environment, cfgs []Configuration) EnvViewCheck {
	byID := make(map[string]Configuration, len(cfgs))
	for _, c := range cfgs {
		byID[c.CfgID] = c
	}
	merged := make(map[string]string)
	origins := make(map[string][]string)
	winner := make(map[string]string)

	for _, m := range env.Members {
		cfg, ok := byID[m.CfgID]
		if !ok || cfg.Deleted {
			continue
		}
		for _, e := range cfg.Entries {
			val := e.Value
			if e.IsSecret {
				val = "******"
			}
			merged[e.Key] = val
			origins[e.Key] = append(origins[e.Key], cfg.Name)
			winner[e.Key] = cfg.Name
		}
	}

	var conflicts []EnvConflict
	for k, srcs := range origins {
		if len(srcs) > 1 {
			conflicts = append(conflicts, EnvConflict{
				Key:             k,
				Sources:         srcs,
				EffectiveSource: winner[k],
			})
		}
	}
	return EnvViewCheck{
		EnvID:     env.EnvID,
		Version:   env.Version,
		Merged:    merged,
		Conflicts: conflicts,
	}
}
