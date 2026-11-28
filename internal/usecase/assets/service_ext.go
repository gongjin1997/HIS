package assets

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
)

func (s *Service) UpdateModelPosition(ctx context.Context, scope domain.Scope, modelID string, posX, posY float64) error {
	return s.repo.UpdateModelPosition(ctx, scope, modelID, posX, posY)
}

func (s *Service) ListHosts(ctx context.Context, scope domain.Scope, keyword string) ([]domain.CMDBHost, error) {
	return s.repo.ListCMDBHosts(ctx, scope, keyword)
}

func (s *Service) GetHost(ctx context.Context, scope domain.Scope, hostID string) (domain.CMDBHost, error) {
	return s.repo.GetCMDBHost(ctx, scope, hostID)
}

func (s *Service) CreateHost(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, h domain.CMDBHost) (domain.CMDBHost, error) {
	out, err := s.repo.CreateCMDBHost(ctx, scope, h)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "CMDB_HOST_CREATE", ResourceType: "cmdb_host", ResourceID: out.HostID, RequestID: tc.TraceID,
		}, "assets", 201, fmt.Sprintf("登记 CMDB 主机 %s (%s)", out.HostName, out.InnerIP))
	}
	return out, err
}

func (s *Service) DeleteHost(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, hostID string) error {
	err := s.repo.DeleteCMDBHost(ctx, scope, hostID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "CMDB_HOST_DELETE", ResourceType: "cmdb_host", ResourceID: hostID, RequestID: tc.TraceID,
		}, "assets", 200, "删除 CMDB 主机 "+hostID)
	}
	return err
}

func (s *Service) SetHostModules(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, hostID string, moduleIDs []string) ([]string, error) {
	res, err := s.repo.SetHostModules(ctx, scope, hostID, moduleIDs)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "CMDB_HOST_MODULES_BIND", ResourceType: "cmdb_host", ResourceID: hostID, RequestID: tc.TraceID,
		}, "assets", 200, fmt.Sprintf("绑定主机 %s 业务模块（共 %d 项）", hostID, len(res)))
	}
	return res, err
}

func (s *Service) ListHostProcesses(ctx context.Context, scope domain.Scope, hostID string) ([]domain.CMDBHostProcess, error) {
	return s.repo.ListHostProcesses(ctx, scope, hostID)
}

func (s *Service) ListHostSystemUsers(ctx context.Context, scope domain.Scope, hostID string) ([]domain.CMDBSystemUser, error) {
	return s.repo.ListHostSystemUsers(ctx, scope, hostID)
}

// TriggerHostScan enforces LR-12 (whitelisted read-only collector plugins only, zero arbitrary scripts)
// and dispatches a real COLLECT_CMDB ExecTask to the target host's online zero-trust Agent.
func (s *Service) TriggerHostScan(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, hostID, nodeID string, plugins []string) (domain.ExecTask, error) {
	if len(plugins) == 0 {
		plugins = append([]string(nil), domain.AllowedCollectorPlugins...)
	}
	for _, p := range plugins {
		if !slices.Contains(domain.AllowedCollectorPlugins, strings.TrimSpace(p)) {
			return domain.ExecTask{}, domain.NewError(domain.ErrValidation, "COLLECTOR_NOT_WHITELISTED", fmt.Sprintf("采集插件 %q 不在签名白名单内（禁止任意扫描脚本）", p), nil)
		}
	}
	host, err := s.repo.GetCMDBHost(ctx, scope, hostID)
	if err != nil {
		return domain.ExecTask{}, err
	}
	targetNode := strings.TrimSpace(nodeID)
	if targetNode == "" {
		targetNode = host.AgentID
	}
	if targetNode == "" {
		// Auto-match online node by hostname or IP
		nodes, _ := s.repo.ListNodesDetailed(ctx, domain.Scope{TenantID: scope.TenantID})
		for _, n := range nodes {
			if n.Status == domain.NodeOnline && (strings.EqualFold(n.Hostname, host.HostName) || n.IPAddress == host.InnerIP) {
				targetNode = n.NodeID
				break
			}
		}
		if targetNode == "" {
			for _, n := range nodes {
				if n.Status == domain.NodeOnline {
					targetNode = n.NodeID
					break
				}
			}
		}
	}
	if targetNode == "" {
		return domain.ExecTask{}, domain.ConflictError("NO_ONLINE_AGENT", "主机尚未绑定在线 Agent 节点，请先接入节点")
	}
	node, err := s.repo.GetNodeByID(ctx, domain.Scope{TenantID: scope.TenantID}, targetNode)
	if err != nil {
		return domain.ExecTask{}, err
	}
	if node.Status == domain.NodeIsolated || node.Status == domain.NodeRevoked {
		return domain.ExecTask{}, domain.ConflictError("NODE_UNAVAILABLE", "目标 Agent 节点已隔离或吊销")
	}

	task, err := s.repo.CreateExecTask(ctx, domain.Scope{TenantID: node.TenantID, AppID: node.AppID}, domain.ExecTask{
		NodeID:       node.NodeID,
		CallerDomain: "cmdb",
		CallerRefID:  host.HostID,
		TaskKind:     "COLLECT_CMDB",
		TimeoutSec:   60,
		CreatedBy:    tc.SubjectID,
		Payload: map[string]any{
			"hostId":        host.HostID,
			"targetScopeId": scope.AppID,
			"plugins":       plugins,
		},
	})
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "CMDB_HOST_SCAN", ResourceType: "cmdb_host", ResourceID: host.HostID, RequestID: tc.TraceID,
		}, "assets", 202, fmt.Sprintf("下发白名单只读采集插件至主机 %s (node=%s)", host.HostName, node.NodeID))
	}
	return task, err
}

func (s *Service) ListDynamicGroups(ctx context.Context, scope domain.Scope) ([]domain.DynamicGroup, error) {
	return s.repo.ListDynamicGroups(ctx, scope)
}

func (s *Service) CreateDynamicGroup(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name, targetKind, modelID, desc string, conds []domain.DynamicCondition) (domain.DynamicGroup, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.DynamicGroup{}, domain.ValidationError("动态分组名称不能为空")
	}
	g, err := s.repo.CreateDynamicGroup(ctx, scope, name, targetKind, modelID, desc, conds, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "CMDB_DYNAMIC_GROUP_CREATE", ResourceType: "dynamic_group", ResourceID: g.GroupID, RequestID: tc.TraceID,
		}, "assets", 201, "创建 CMDB 动态分组 "+g.GroupName)
	}
	return g, err
}

func (s *Service) DeleteDynamicGroup(ctx context.Context, scope domain.Scope, groupID string) error {
	return s.repo.DeleteDynamicGroup(ctx, scope, groupID)
}

func (s *Service) PreviewDynamicGroup(ctx context.Context, scope domain.Scope, conds []domain.DynamicCondition) ([]domain.CMDBHost, error) {
	if err := domain.ValidateDynamicConditions(conds); err != nil {
		return nil, err
	}
	hosts, err := s.repo.ListCMDBHosts(ctx, scope, "")
	if err != nil {
		return nil, err
	}
	matched := make([]domain.CMDBHost, 0)
	for _, h := range hosts {
		if domain.MatchHostDynamicConditions(h, conds) {
			matched = append(matched, h)
		}
	}
	return matched, nil
}

func (s *Service) GetStatistics(ctx context.Context, scope domain.Scope) (domain.AssetStatistics, error) {
	models, err := s.repo.ListAssetModels(ctx, scope)
	if err != nil {
		return domain.AssetStatistics{}, err
	}
	instances, err := s.repo.ListAssetInstances(ctx, scope, "", "")
	if err != nil {
		return domain.AssetStatistics{}, err
	}
	hosts, err := s.repo.ListCMDBHosts(ctx, scope, "")
	if err != nil {
		return domain.AssetStatistics{}, err
	}
	dgroups, _ := s.repo.ListDynamicGroups(ctx, scope)

	stats := domain.AssetStatistics{
		TotalModels:     len(models),
		TotalInstances:  len(instances),
		TotalHosts:      len(hosts),
		ByModel:         make(map[string]int),
		ByArch:          make(map[string]int),
		DynamicGroupCnt: len(dgroups),
	}
	for _, inst := range instances {
		key := inst.ModelName
		if key == "" {
			key = inst.ModelID
		}
		stats.ByModel[key]++
	}
	for _, h := range hosts {
		if h.AgentOnline {
			stats.OnlineHosts++
		}
		stats.TotalCPU += h.CPUCores
		stats.TotalMemoryMB += h.MemoryMB
		stats.TotalDiskGB += h.DiskGB
		arch := h.OSArch
		if arch == "" {
			arch = "unknown"
		}
		stats.ByArch[arch]++
	}
	return stats, nil
}
