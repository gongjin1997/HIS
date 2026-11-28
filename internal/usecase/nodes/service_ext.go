package nodes

import (
	"context"
	"fmt"
	"strings"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
)

func (s *Service) ListNodesDetailed(ctx context.Context, scope domain.Scope) ([]domain.Node, error) {
	return s.repo.ListNodesDetailed(ctx, scope)
}

func (s *Service) GetNode(ctx context.Context, scope domain.Scope, nodeID string) (domain.Node, error) {
	return s.repo.GetNodeByID(ctx, scope, nodeID)
}

func (s *Service) HeartbeatWithMetrics(ctx context.Context, node domain.Node, ipAddr, agentVer, zone, relayID string, metrics domain.HostMetrics) (domain.Node, error) {
	n, err := s.Heartbeat(ctx, node, ipAddr, agentVer)
	if err != nil {
		return n, err
	}
	_ = s.repo.UpdateNodeMetrics(ctx, node.NodeID, zone, relayID, metrics)
	if zone != "" {
		n.Zone = zone
	}
	if relayID != "" {
		n.RelayID = relayID
	}
	n.Metrics = metrics
	// Sync host online status if a CMDBHost exists with matching hostname or IP
	hosts, herr := s.repo.ListCMDBHosts(ctx, domain.Scope{TenantID: node.TenantID, AppID: node.AppID}, "")
	if herr == nil {
		for _, h := range hosts {
			if h.AgentID == node.NodeID || strings.EqualFold(h.HostName, n.Hostname) || (n.IPAddress != "" && h.InnerIP == n.IPAddress) {
				_, _ = s.repo.UpdateCMDBHostFacts(ctx, domain.Scope{TenantID: node.TenantID, AppID: node.AppID},
					h.HostID, n.OSArch, metrics.OSInfo, metrics.KernelVersion, metrics.CPUCores, metrics.MemoryTotalMB, metrics.DiskTotalGB, node.NodeID, true)
			}
		}
	}
	return n, nil
}

func (s *Service) ListRelays(ctx context.Context, scope domain.Scope) ([]domain.ExecRelay, error) {
	return s.repo.ListExecRelays(ctx, scope)
}

func (s *Service) RegisterRelay(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, rl domain.ExecRelay) (domain.ExecRelay, error) {
	rl.RelayName = strings.TrimSpace(rl.RelayName)
	if rl.RelayName == "" {
		return domain.ExecRelay{}, domain.ValidationError("Relay 节点名称不能为空")
	}
	out, err := s.repo.UpsertExecRelay(ctx, scope, rl)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "EXEC_RELAY_UPSERT", ResourceType: "exec_relay", ResourceID: out.RelayID, RequestID: tc.TraceID,
		}, "nodes", 200, fmt.Sprintf("登记区域中转节点 %s (zone=%s)", out.RelayName, out.Zone))
	}
	return out, err
}

func (s *Service) ListHostGroups(ctx context.Context, scope domain.Scope) ([]domain.HostGroup, error) {
	return s.repo.ListHostGroups(ctx, scope)
}

func (s *Service) CreateHostGroup(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name, desc string, nodeIDs []string) (domain.HostGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.HostGroup{}, domain.ValidationError("主机组名称不能为空")
	}
	g, err := s.repo.CreateHostGroup(ctx, scope, name, desc, nodeIDs)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "NODE_HOSTGROUP_CREATE", ResourceType: "host_group", ResourceID: g.GroupID, RequestID: tc.TraceID,
		}, "nodes", 201, "创建主机组 "+g.Name)
	}
	return g, err
}

func (s *Service) SetHostGroupMembers(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, groupID string, nodeIDs []string) error {
	err := s.repo.SetHostGroupMembers(ctx, scope, groupID, nodeIDs)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "NODE_HOSTGROUP_MEMBERS", ResourceType: "host_group", ResourceID: groupID, RequestID: tc.TraceID,
		}, "nodes", 200, fmt.Sprintf("更新主机组 %s 成员（共 %d 节点）", groupID, len(nodeIDs)))
	}
	return err
}

func (s *Service) DeleteHostGroup(ctx context.Context, scope domain.Scope, groupID string) error {
	return s.repo.DeleteHostGroup(ctx, scope, groupID)
}

// Agent Task Queue Operations
func (s *Service) PollNextTask(ctx context.Context, node domain.Node) (*domain.ExecTask, error) {
	return s.repo.PollNextExecTaskForNode(ctx, node)
}

func (s *Service) AppendTaskLog(ctx context.Context, node domain.Node, execTaskID, stream, chunk string) error {
	return s.repo.AppendExecTaskLog(ctx, node, execTaskID, stream, chunk)
}

// CompleteTask commits an Agent's execution result and propagates outcomes to BasicOM targets and CMDB discovery tables.
func (s *Service) CompleteTask(ctx context.Context, node domain.Node, execTaskID, status string, exitCode int, outputs map[string]any, outputLog, errMsg string, durationMs int64) (domain.ExecTask, error) {
	t, err := s.repo.CompleteExecTask(ctx, node, execTaskID, status, exitCode, outputs, outputLog, errMsg)
	if err != nil {
		return t, err
	}
	scope := domain.Scope{TenantID: node.TenantID, AppID: node.AppID}
	switch t.CallerDomain {
	case "basicom":
		if t.CallerRefID != "" {
			_ = s.repo.SyncBasicOMTarget(ctx, scope, t.CallerRefID, t.ExecTaskID, status, exitCode, t.OutputLog, durationMs)
		}
	case "cmdb":
		if status == "SUCCEEDED" && t.CallerRefID != "" {
			targetScope := scope
			if app, ok := t.Payload["targetScopeId"].(string); ok && app != "" {
				targetScope.AppID = app
			}
			s.applyCMDBDiscoveryOutputs(ctx, targetScope, t.CallerRefID, node.NodeID, outputs)
		}
	}
	return t, nil
}

func (s *Service) applyCMDBDiscoveryOutputs(ctx context.Context, scope domain.Scope, hostID, nodeID string, outputs map[string]any) {
	osArch, _ := outputs["os_arch"].(string)
	osInfo, _ := outputs["os_info"].(string)
	kernel, _ := outputs["kernel_version"].(string)
	cpu := int(asFloat(outputs["cpu_cores"]))
	memMB := int64(asFloat(outputs["memory_mb"]))
	diskGB := int64(asFloat(outputs["disk_gb"]))
	_, _ = s.repo.UpdateCMDBHostFacts(ctx, scope, hostID, osArch, osInfo, kernel, cpu, memMB, diskGB, nodeID, true)

	var procs []domain.CMDBHostProcess
	if rawProcs, ok := outputs["processes"].([]any); ok {
		for _, item := range rawProcs {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			procs = append(procs, domain.CMDBHostProcess{
				ProcName:   asString(m["proc_name"]),
				PID:        int(asFloat(m["pid"])),
				ListenPort: int(asFloat(m["listen_port"])),
				RunUser:    asString(m["run_user"]),
				CmdLine:    asString(m["cmd_line"]),
				Status:     "RUNNING",
			})
		}
	}
	var users []domain.CMDBSystemUser
	if rawUsers, ok := outputs["system_users"].([]any); ok {
		for _, item := range rawUsers {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			users = append(users, domain.CMDBSystemUser{
				OSUsername:  asString(m["os_username"]),
				UID:         int(asFloat(m["uid"])),
				GID:         int(asFloat(m["gid"])),
				HomeDir:     asString(m["home_dir"]),
				Shell:       asString(m["shell"]),
				AccountKind: asString(m["account_kind"]),
			})
		}
	}
	if len(procs) > 0 || len(users) > 0 {
		_ = s.repo.ReplaceHostDiscovery(ctx, scope, hostID, procs, users)
	}
}

func (s *Service) ListExecTasks(ctx context.Context, scope domain.Scope, nodeID string, limit int) ([]domain.ExecTask, error) {
	return s.repo.ListExecTasks(ctx, scope, nodeID, limit)
}

func (s *Service) GetExecTask(ctx context.Context, scope domain.Scope, execTaskID string) (domain.ExecTask, error) {
	return s.repo.GetExecTask(ctx, scope, execTaskID)
}

func asFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return 0
	}
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
