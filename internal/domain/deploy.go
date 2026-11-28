package domain

import (
	"fmt"
	"strings"
	"time"
)

type JobState string

const (
	JobPending     JobState = "PENDING"
	JobRunning     JobState = "RUNNING"
	JobPaused      JobState = "PAUSED"
	JobSucceeded   JobState = "SUCCEEDED"
	JobFailed      JobState = "FAILED"
	JobCancelled   JobState = "CANCELLED"
	JobRollingBack JobState = "ROLLING_BACK"
	JobRolledBack  JobState = "ROLLED_BACK"
)

func (s JobState) IsTerminal() bool {
	return s == JobSucceeded || s == JobFailed || s == JobCancelled || s == JobRolledBack
}

type TaskState string

const (
	TaskPending     TaskState = "PENDING"
	TaskReady       TaskState = "READY"
	TaskRunning     TaskState = "RUNNING"
	TaskReconciling TaskState = "RECONCILING"
	TaskSucceeded   TaskState = "SUCCEEDED"
	TaskFailed      TaskState = "FAILED"
	TaskCancelled   TaskState = "CANCELLED"
	TaskSkipped     TaskState = "SKIPPED"
)

func (s TaskState) IsTerminal() bool {
	return s == TaskSucceeded || s == TaskFailed || s == TaskCancelled || s == TaskSkipped
}

// ParamMappingRef binds an upstream task output key to a downstream task input key (LiveOps 03.6).
type ParamMappingRef struct {
	FromOutput string `json:"from_output"`
	ToInput    string `json:"to_input"`
}

type DeployModelStep struct {
	StepKey    string         `json:"step_key"`
	Name       string         `json:"name"`
	StepType   string         `json:"step_type"` // exec_script | transfer_file | tcp_probe | http_hook | config_sync | cloud_iac | approval_gate | CHECK | VERIFY
	Enabled    bool           `json:"enabled"`
	TimeoutSec int            `json:"timeout_sec"`
	Payload    map[string]any `json:"payload"`
}

type DeployAppModel struct {
	TenantID     string            `json:"tenant_id"`
	AppID        string            `json:"app_id"`
	ModelID      string            `json:"model_id"`
	ProjectID    string            `json:"project_id"`
	ModelName    string            `json:"model_name"`
	ModelVersion string            `json:"model_version"`
	Description  string            `json:"description"`
	ParamsSchema []map[string]any  `json:"params_schema"`
	Steps        []DeployModelStep `json:"steps"`
	DeployCount  int64             `json:"deploy_count"`
	Version      int64             `json:"version"`
	CreatedBy    string            `json:"created_by"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

type DeployGroupNode struct {
	NodeKey         string         `json:"node_key"`
	Name            string         `json:"name"`
	ModelID         string         `json:"model_id,omitempty"`
	StepType        string         `json:"step_type"`
	TargetNodeID    string         `json:"target_node_id,omitempty"`
	TimeoutSec      int            `json:"timeout_sec"`
	OnFailure       string         `json:"on_failure"` // ABORT_DOWNSTREAM | CONTINUE
	RollbackModelID string         `json:"rollback_model_id,omitempty"`
	Payload         map[string]any `json:"payload,omitempty"`
}

type DeployGroupEdge struct {
	FromNode      string            `json:"from_node"`
	ToNode        string            `json:"to_node"`
	ParamMappings []ParamMappingRef `json:"param_mappings,omitempty"`
}

type DeployModelGroup struct {
	TenantID     string            `json:"tenant_id"`
	AppID        string            `json:"app_id"`
	GroupID      string            `json:"group_id"`
	ProjectID    string            `json:"project_id"`
	GroupName    string            `json:"group_name"`
	GroupVersion string            `json:"group_version"`
	EnvTier      string            `json:"env_tier"`
	Description  string            `json:"description"`
	Nodes        []DeployGroupNode `json:"nodes"`
	Edges        []DeployGroupEdge `json:"edges"`
	Version      int64             `json:"version"`
	CreatedBy    string            `json:"created_by"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

// ValidateGroupDAG performs Kahn topological acyclicity and edge endpoint validation on a DeployModelGroup.
func ValidateGroupDAG(nodes []DeployGroupNode, edges []DeployGroupEdge) ([]string, error) {
	if len(nodes) == 0 {
		return nil, ValidationError("DAG 编排组至少包含 1 个节点")
	}
	inDeg := make(map[string]int, len(nodes))
	adj := make(map[string][]string, len(nodes))
	keys := make([]string, 0, len(nodes))
	for _, n := range nodes {
		k := strings.TrimSpace(n.NodeKey)
		if k == "" {
			return nil, ValidationError("DAG 节点 node_key 不能为空")
		}
		if _, dup := inDeg[k]; dup {
			return nil, ValidationError(fmt.Sprintf("DAG 存在重复节点 %q", k))
		}
		inDeg[k] = 0
		keys = append(keys, k)
	}
	seenEdge := make(map[string]struct{}, len(edges))
	for _, e := range edges {
		if e.FromNode == e.ToNode {
			return nil, ValidationError(fmt.Sprintf("DAG 存在自环节点 %q", e.FromNode))
		}
		if _, ok := inDeg[e.FromNode]; !ok {
			return nil, ValidationError(fmt.Sprintf("DAG 边引用未知上游节点 %q", e.FromNode))
		}
		if _, ok := inDeg[e.ToNode]; !ok {
			return nil, ValidationError(fmt.Sprintf("DAG 边引用未知下游节点 %q", e.ToNode))
		}
		ek := e.FromNode + "->" + e.ToNode
		if _, dup := seenEdge[ek]; dup {
			return nil, ValidationError(fmt.Sprintf("DAG 存在重复依赖边 %s", ek))
		}
		seenEdge[ek] = struct{}{}
		adj[e.FromNode] = append(adj[e.FromNode], e.ToNode)
		inDeg[e.ToNode]++
	}
	queue := make([]string, 0, len(keys))
	for _, k := range keys {
		if inDeg[k] == 0 {
			queue = append(queue, k)
		}
	}
	order := make([]string, 0, len(keys))
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		order = append(order, cur)
		for _, nxt := range adj[cur] {
			inDeg[nxt]--
			if inDeg[nxt] == 0 {
				queue = append(queue, nxt)
			}
		}
	}
	if len(order) != len(keys) {
		var cycle []string
		for _, k := range keys {
			if inDeg[k] > 0 {
				cycle = append(cycle, k)
			}
		}
		return nil, NewError(ErrValidation, "PARAM_DAG_CYCLE", fmt.Sprintf("DAG 存在循环依赖（涉及节点: %s）", strings.Join(cycle, ", ")), map[string]any{"cycleNodes": cycle})
	}
	return order, nil
}

type CloudAccount struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	AccountID   string    `json:"account_id"`
	AccountName string    `json:"account_name"`
	Provider    string    `json:"provider"` // k8s | huawei | aliyun | aws | private
	Region      string    `json:"region"`
	Endpoint    string    `json:"endpoint"`
	CredsCipher string    `json:"-"`
	Status      string    `json:"status"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ResourceStack struct {
	TenantID     string         `json:"tenant_id"`
	AppID        string         `json:"app_id"`
	StackID      string         `json:"stack_id"`
	ProjectID    string         `json:"project_id"`
	AccountID    string         `json:"account_id"`
	StackName    string         `json:"stack_name"`
	EngineKind   string         `json:"engine_kind"` // terraform | csb_ros | k8s_manifest
	TemplateBody string         `json:"template_body"`
	Params       map[string]any `json:"params"`
	Outputs      map[string]any `json:"outputs"`
	Status       string         `json:"status"` // DRAFT | APPLYING | ACTIVE | FAILED | DESTROYED
	LastError    string         `json:"last_error,omitempty"`
	Version      int64          `json:"version"`
	CreatedBy    string         `json:"created_by"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
}

type DeployJob struct {
	TenantID        string       `json:"tenant_id"`
	AppID           string       `json:"app_id"`
	JobID           string       `json:"job_id"`
	ProjectID       string       `json:"project_id"`
	Name            string       `json:"name"`
	TriggerType     string       `json:"trigger_type"`
	State           JobState     `json:"state"`
	CancelRequested bool         `json:"cancel_requested"`
	Version         int64        `json:"version"`
	LastSeq         int64        `json:"last_seq"`
	MinRetainedSeq  int64        `json:"min_retained_seq"`
	SpecJSON        string       `json:"spec_json"`
	SummaryJSON     string       `json:"summary_json"`
	CreatedBy       string       `json:"created_by"`
	CreatedAt       time.Time    `json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
	FinishedAt      *time.Time   `json:"finished_at,omitempty"`
	Tasks           []DeployTask `json:"tasks,omitempty"`
	Edges           []DeployEdge `json:"edges,omitempty"`
}

type DeployTask struct {
	TenantID   string         `json:"tenant_id"`
	AppID      string         `json:"app_id"`
	JobID      string         `json:"job_id"`
	TaskID     string         `json:"task_id"`
	TaskKey    string         `json:"task_key"`
	Name       string         `json:"name"`
	TaskType   string         `json:"task_type"`
	NodeID     string         `json:"node_id"`
	Payload    map[string]any `json:"payload"`
	State      TaskState      `json:"state"`
	Remaining  int            `json:"remaining"`
	LeaseEpoch int64          `json:"lease_epoch"`
	AttemptNo  int            `json:"attempt_no"`
	Owner      string         `json:"owner"`
	LeaseUntil *time.Time     `json:"lease_until,omitempty"`
	ActionKey  string         `json:"action_key"`
	MaxRetries int            `json:"max_retries"`
	LastError  string         `json:"last_error,omitempty"`
	ResultJSON string         `json:"result_json,omitempty"`
	StartedAt  *time.Time     `json:"started_at,omitempty"`
	FinishedAt *time.Time     `json:"finished_at,omitempty"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

type DeployEdge struct {
	TenantID      string            `json:"tenant_id"`
	AppID         string            `json:"app_id"`
	JobID         string            `json:"job_id"`
	FromTaskID    string            `json:"from_task_id"`
	ToTaskID      string            `json:"to_task_id"`
	Satisfied     bool              `json:"satisfied"`
	ParamMappings []ParamMappingRef `json:"param_mappings,omitempty"`
}

type DeployAttempt struct {
	TenantID     string     `json:"tenant_id"`
	AppID        string     `json:"app_id"`
	JobID        string     `json:"job_id"`
	TaskID       string     `json:"task_id"`
	AttemptNo    int        `json:"attempt_no"`
	LeaseEpoch   int64      `json:"lease_epoch"`
	Owner        string     `json:"owner"`
	ActionKey    string     `json:"action_key"`
	State        TaskState  `json:"state"`
	ErrorMessage string     `json:"error_message,omitempty"`
	StartedAt    time.Time  `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
}

type DeployReceipt struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	Provider    string    `json:"provider"`
	ReceiptID   string    `json:"receipt_id"`
	JobID       string    `json:"job_id"`
	TaskID      string    `json:"task_id"`
	AttemptNo   int       `json:"attempt_no"`
	LeaseEpoch  int64     `json:"lease_epoch"`
	Status      TaskState `json:"status"` // SUCCEEDED | FAILED | CANCELLED
	Digest      string    `json:"digest"`
	PayloadJSON string    `json:"payload_json"`
	ReceivedAt  time.Time `json:"received_at"`
}

type TimelineEvent struct {
	TenantID    string    `json:"tenant_id"`
	AppID       string    `json:"app_id"`
	JobID       string    `json:"job_id"`
	Seq         int64     `json:"seq"`
	EventType   string    `json:"event_type"`
	TaskID      string    `json:"task_id,omitempty"`
	AttemptNo   int       `json:"attempt_no,omitempty"`
	LeaseEpoch  int64     `json:"lease_epoch,omitempty"`
	Message     string    `json:"message"`
	PayloadJSON string    `json:"payload_json,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type OutboxEvent struct {
	EventID       string     `json:"event_id"`
	TenantID      string     `json:"tenant_id"`
	AppID         string     `json:"app_id"`
	DedupKey      string     `json:"dedup_key"`
	Topic         string     `json:"topic"`
	AggregateType string     `json:"aggregate_type"`
	AggregateID   string     `json:"aggregate_id"`
	PayloadJSON   string     `json:"payload_json"`
	Status        string     `json:"status"` // PENDING | PUBLISHED
	PublishedAt   *time.Time `json:"published_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type JobSnapshot struct {
	Job      DeployJob       `json:"job"`
	Tasks    []DeployTask    `json:"tasks"`
	Edges    []DeployEdge    `json:"edges"`
	Timeline []TimelineEvent `json:"timeline,omitempty"`
	LastSeq  int64           `json:"last_seq"`
}

// ReduceJobState computes the deterministic aggregate state of a DeployJob from its tasks and cancel_requested flag
// (implements LiveOps D12 & D18 convergence rules).
func ReduceJobState(tasks []DeployTask, cancelRequested bool) JobState {
	if len(tasks) == 0 {
		if cancelRequested {
			return JobCancelled
		}
		return JobSucceeded
	}
	var active, failed, cancelled, succeeded, skipped int
	for _, t := range tasks {
		switch t.State {
		case TaskRunning, TaskReconciling, TaskReady, TaskPending:
			active++
		case TaskSucceeded:
			succeeded++
		case TaskFailed:
			failed++
		case TaskCancelled:
			cancelled++
		case TaskSkipped:
			skipped++
		}
	}
	if active > 0 {
		return JobRunning
	}
	if cancelRequested || cancelled > 0 {
		if failed > 0 {
			return JobFailed
		}
		return JobCancelled
	}
	if failed > 0 {
		return JobFailed
	}
	if succeeded+skipped == len(tasks) {
		return JobSucceeded
	}
	return JobRunning
}
