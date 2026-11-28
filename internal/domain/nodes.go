package domain

import "time"

type NodeStatus string

const (
	NodeOnline   NodeStatus = "ONLINE"
	NodeDegraded NodeStatus = "DEGRADED"
	NodeOffline  NodeStatus = "OFFLINE"
	NodeIsolated NodeStatus = "ISOLATED"
	NodeRevoked  NodeStatus = "REVOKED"
)

const (
	NodeHeartbeatInterval  = 15 * time.Second
	NodeDegradedThreshold  = 30 * time.Second
	NodeOfflineThreshold   = 45 * time.Second
	NodeCredGraceWindow    = 5 * time.Minute
	NodeEnrollTokenDefault = 15 * time.Minute
)

type EnrollToken struct {
	TenantID     string            `json:"tenant_id"`
	AppID        string            `json:"app_id"`
	TokenID      string            `json:"token_id"`
	RawToken     string            `json:"token,omitempty"` // Only populated once at issuance
	TokenHash    string            `json:"-"`
	Labels       map[string]string `json:"labels"`
	ExpiresAt    time.Time         `json:"expires_at"`
	UsedAt       *time.Time        `json:"used_at,omitempty"`
	UsedByNodeID string            `json:"used_by_node_id,omitempty"`
	CreatedBy    string            `json:"created_by"`
	CreatedAt    time.Time         `json:"created_at"`
}

type HostMetrics struct {
	OSInfo        string  `json:"os_info,omitempty"`
	KernelVersion string  `json:"kernel_version,omitempty"`
	CPUCores      int     `json:"cpu_cores,omitempty"`
	MemoryTotalMB int64   `json:"memory_total_mb,omitempty"`
	MemoryUsedMB  int64   `json:"memory_used_mb,omitempty"`
	DiskTotalGB   int64   `json:"disk_total_gb,omitempty"`
	DiskUsedGB    int64   `json:"disk_used_gb,omitempty"`
	Load1         float64 `json:"load1,omitempty"`
	UptimeSec     int64   `json:"uptime_sec,omitempty"`
}

type Node struct {
	TenantID      string            `json:"tenant_id"`
	AppID         string            `json:"app_id"`
	NodeID        string            `json:"node_id"`
	Hostname      string            `json:"hostname"`
	IPAddress     string            `json:"ip_address"`
	OSArch        string            `json:"os_arch"`
	AgentVersion  string            `json:"agent_version"`
	Zone          string            `json:"zone"`
	RelayID       string            `json:"relay_id,omitempty"`
	Status        NodeStatus        `json:"status"`
	Labels        map[string]string `json:"labels"`
	Metrics       HostMetrics       `json:"metrics"`
	TokenHash     string            `json:"-"`
	PrevTokenHash string            `json:"-"`
	PrevExpiresAt *time.Time        `json:"prev_expires_at,omitempty"`
	CredVersion   int64             `json:"cred_version"`
	LastSeenAt    time.Time         `json:"last_seen_at"`
	EnrolledAt    time.Time         `json:"enrolled_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
}

type ExecRelay struct {
	TenantID      string    `json:"tenant_id"`
	AppID         string    `json:"app_id"`
	RelayID       string    `json:"relay_id"`
	ParentRelayID string    `json:"parent_relay_id,omitempty"`
	RelayName     string    `json:"relay_name"`
	Zone          string    `json:"zone"`
	EndpointURL   string    `json:"endpoint_url"`
	Status        string    `json:"status"` // ONLINE | OFFLINE | DRAINING
	CASHits       int64     `json:"cas_hits"`
	CASMisses     int64     `json:"cas_misses"`
	RelayVersion  string    `json:"relay_version"`
	LastSeenAt    time.Time `json:"last_seen_at"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type HostGroup struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	GroupID     string    `json:"group_id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	NodeIDs     []string  `json:"node_ids,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type ExecTask struct {
	TenantID     string         `json:"tenant_id"`
	AppID        string         `json:"app_id"`
	ExecTaskID   string         `json:"exec_task_id"`
	NodeID       string         `json:"node_id"`
	CallerDomain string         `json:"caller_domain"` // deploy | basicom | cmdb | delivery
	CallerRefID  string         `json:"caller_ref_id"`
	TaskKind     string         `json:"task_kind"` // EXEC | TRANSFER | PROBE | COLLECT_CMDB | UPGRADE
	Payload      map[string]any `json:"payload"`
	Ed25519Sig   string         `json:"ed25519_sig,omitempty"`
	Status       string         `json:"status"` // QUEUED | RUNNING | SUCCEEDED | FAILED | TIMED_OUT | CANCELLED
	ExitCode     int            `json:"exit_code"`
	Outputs      map[string]any `json:"outputs"`
	OutputLog    string         `json:"output_log"`
	ErrorMessage string         `json:"error_message,omitempty"`
	TimeoutSec   int            `json:"timeout_sec"`
	CreatedBy    string         `json:"created_by"`
	StartedAt    *time.Time     `json:"started_at,omitempty"`
	FinishedAt   *time.Time     `json:"finished_at,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

type ExecTaskLog struct {
	TenantID   string    `json:"tenant_id"`
	AppID      string    `json:"app_id"`
	ExecTaskID string    `json:"exec_task_id"`
	Seq        int64     `json:"seq"`
	Stream     string    `json:"stream"` // stdout | stderr
	ChunkText  string    `json:"chunk_text"`
	CreatedAt  time.Time `json:"created_at"`
}

type Distribution struct {
	TenantID       string                   `json:"tenant_id"`
	AppID          string                   `json:"app_id"`
	DistID         string                   `json:"dist_id"`
	ArtifactFileID string                   `json:"artifact_file_id"`
	TargetNodeID   string                   `json:"target_node_id"`
	TotalBytes     int64                    `json:"total_bytes"`
	VerifiedBytes  int64                    `json:"verified_bytes"`
	SHA256         string                   `json:"sha256"`
	State          string                   `json:"state"` // PENDING | STREAMING | VERIFIED | FAILED
	Checkpoints    []DistributionCheckpoint `json:"checkpoints,omitempty"`
	CreatedAt      time.Time                `json:"created_at"`
	UpdatedAt      time.Time                `json:"updated_at"`
}

type DistributionCheckpoint struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	DistID      string    `json:"dist_id"`
	ChunkIndex  int       `json:"chunk_index"`
	ChunkOffset int64     `json:"chunk_offset"`
	ChunkBytes  int64     `json:"chunk_bytes"`
	ChunkSHA256 string    `json:"chunk_sha256"`
	AckedAt     time.Time `json:"acked_at"`
}

// EvaluateNodeHealth computes LiveOps heartbeat-derived status (15s heartbeat / >30s DEGRADED / >45s OFFLINE)
// while never overriding explicit administrative ISOLATED or REVOKED states.
func EvaluateNodeHealth(current NodeStatus, lastSeen, now time.Time) NodeStatus {
	if current == NodeIsolated || current == NodeRevoked {
		return current
	}
	age := now.Sub(lastSeen)
	if age > NodeOfflineThreshold {
		return NodeOffline
	}
	if age > NodeDegradedThreshold {
		return NodeDegraded
	}
	return NodeOnline
}
