package deploy

import (
	"context"
	"fmt"
	"strings"

	"github.com/kinstall/kinstall/internal/adapter/store"
	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/dag"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

func (s *Service) ListAppModels(ctx context.Context, scope domain.Scope) ([]domain.DeployAppModel, error) {
	return s.repo.ListDeployAppModels(ctx, scope)
}

func (s *Service) CreateAppModel(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, m domain.DeployAppModel) (domain.DeployAppModel, error) {
	m.ModelName = strings.TrimSpace(m.ModelName)
	if m.ModelName == "" || len(m.Steps) == 0 {
		return domain.DeployAppModel{}, domain.ValidationError("应用模型名称与步骤列表不能为空")
	}
	out, err := s.repo.CreateDeployAppModel(ctx, scope, m, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DEPLOY_MODEL_CREATE", ResourceType: "deploy_model", ResourceID: out.ModelID, RequestID: tc.TraceID,
		}, "deploy", 201, "创建应用部署模型 "+out.ModelName)
	}
	return out, err
}

func (s *Service) DeleteAppModel(ctx context.Context, scope domain.Scope, modelID string) error {
	return s.repo.DeleteDeployAppModel(ctx, scope, modelID)
}

func (s *Service) ListModelGroups(ctx context.Context, scope domain.Scope) ([]domain.DeployModelGroup, error) {
	return s.repo.ListDeployModelGroups(ctx, scope)
}

func (s *Service) CreateModelGroup(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, g domain.DeployModelGroup) (domain.DeployModelGroup, error) {
	g.GroupName = strings.TrimSpace(g.GroupName)
	if g.GroupName == "" {
		return domain.DeployModelGroup{}, domain.ValidationError("DAG 编排组名称不能为空")
	}
	out, err := s.repo.CreateDeployModelGroup(ctx, scope, g, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DEPLOY_GROUP_CREATE", ResourceType: "deploy_model_group", ResourceID: out.GroupID, RequestID: tc.TraceID,
		}, "deploy", 201, fmt.Sprintf("保存显式 DAG 编排组 %s (%d 节点, %d 边)", out.GroupName, len(out.Nodes), len(out.Edges)))
	}
	return out, err
}

func (s *Service) DeleteModelGroup(ctx context.Context, scope domain.Scope, groupID string) error {
	return s.repo.DeleteDeployModelGroup(ctx, scope, groupID)
}

// RunModelGroup instantiates an explicit DAG Model Group into a live DeployJob and binds cross-node parameter mappings.
func (s *Service) RunModelGroup(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, groupID, idemKey string, runtimeInputs map[string]any) (store.SubmitJobOutcome, error) {
	grp, err := s.repo.GetDeployModelGroup(ctx, scope, groupID)
	if err != nil {
		return store.SubmitJobOutcome{}, err
	}
	if strings.TrimSpace(idemKey) == "" {
		idemKey = id.New("run")
	}
	tasks := make([]store.SubmitTaskInput, 0, len(grp.Nodes))
	for i, n := range grp.Nodes {
		payload := make(map[string]any)
		for k, v := range runtimeInputs {
			payload[k] = v
		}
		for k, v := range n.Payload {
			payload[k] = v
		}
		stepType := n.StepType
		if stepType == "" {
			stepType = "CHECK"
		}
		tasks = append(tasks, store.SubmitTaskInput{
			Key:       n.NodeKey,
			Name:      n.Name,
			TaskType:  stepType,
			NodeID:    n.TargetNodeID,
			TaskOrder: (i + 1) * 10,
			Payload:   payload,
		})
	}
	edges := make([]dag.EdgeSpec, 0, len(grp.Edges))
	for _, e := range grp.Edges {
		edges = append(edges, dag.EdgeSpec{From: e.FromNode, To: e.ToNode})
	}
	out, err := s.SubmitJob(ctx, tc, scope, idemKey, "", SubmitJobRequest{
		Name:          fmt.Sprintf("%s (%s)", grp.GroupName, grp.GroupVersion),
		ProjectID:     grp.ProjectID,
		TriggerType:   "MODEL_GROUP",
		ExplicitGraph: true,
		Tasks:         tasks,
		Edges:         edges,
	})
	if err != nil {
		return out, err
	}
	// Persist cross-node parameter mappings on deploy_edges
	if !out.Replayed {
		keyToTaskID := make(map[string]string, len(out.Snapshot.Tasks))
		for _, t := range out.Snapshot.Tasks {
			keyToTaskID[t.TaskKey] = t.TaskID
		}
		for _, e := range grp.Edges {
			if len(e.ParamMappings) > 0 {
				fromID, ok1 := keyToTaskID[e.FromNode]
				toID, ok2 := keyToTaskID[e.ToNode]
				if ok1 && ok2 {
					_ = s.repo.SaveEdgeParamMappings(ctx, scope, out.Snapshot.Job.JobID, fromID, toID, e.ParamMappings)
				}
			}
		}
	}
	return out, nil
}

func (s *Service) PauseJob(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, jobID string) (domain.DeployJob, error) {
	j, err := s.repo.PauseDeployJob(ctx, scope, jobID, tc.Username)
	if err == nil {
		s.hub.Notify(jobID, j.LastSeq)
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DEPLOY_JOB_PAUSE", ResourceType: "deploy_job", ResourceID: jobID, RequestID: tc.TraceID,
		}, "deploy", 200, "暂停部署作业 "+jobID)
	}
	return j, err
}

func (s *Service) ResumeJob(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, jobID string) (domain.DeployJob, error) {
	j, err := s.repo.ResumeDeployJob(ctx, scope, jobID, tc.Username)
	if err == nil {
		s.hub.Notify(jobID, j.LastSeq)
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DEPLOY_JOB_RESUME", ResourceType: "deploy_job", ResourceID: jobID, RequestID: tc.TraceID,
		}, "deploy", 200, "恢复部署作业 "+jobID)
	}
	return j, err
}

func (s *Service) RollbackJob(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, origJobID string) (store.SubmitJobOutcome, error) {
	orig, err := s.repo.GetJobSnapshot(ctx, scope, origJobID, false)
	if err != nil {
		return store.SubmitJobOutcome{}, err
	}
	tasks := make([]store.SubmitTaskInput, 0, len(orig.Tasks))
	// Reverse task order for compensating rollback steps
	for i := len(orig.Tasks) - 1; i >= 0; i-- {
		t := orig.Tasks[i]
		tasks = append(tasks, store.SubmitTaskInput{
			Key:       "rb_" + t.TaskKey,
			Name:      "回滚: " + t.Name,
			TaskType:  "VERIFY",
			NodeID:    t.NodeID,
			TaskOrder: (len(orig.Tasks) - i) * 10,
			Payload:   map[string]any{"rollbackOfJob": origJobID, "rollbackOfTask": t.TaskKey},
		})
	}
	return s.SubmitJob(ctx, tc, scope, id.New("rb"), "", SubmitJobRequest{
		Name:        "回滚作业: " + orig.Job.Name,
		ProjectID:   orig.Job.ProjectID,
		TriggerType: "ROLLBACK",
		Tasks:       tasks,
	})
}

func (s *Service) ListCloudAccounts(ctx context.Context, scope domain.Scope) ([]domain.CloudAccount, error) {
	return s.repo.ListCloudAccounts(ctx, scope)
}

func (s *Service) CreateCloudAccount(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name, provider, region, endpoint, credsPlain string) (domain.CloudAccount, error) {
	name, provider = strings.TrimSpace(name), strings.TrimSpace(provider)
	if name == "" || provider == "" {
		return domain.CloudAccount{}, domain.ValidationError("云账号名称与云厂商标识不能为空")
	}
	acc, err := s.repo.CreateCloudAccount(ctx, scope, name, provider, region, endpoint, credsPlain, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DEPLOY_CLOUD_ACCOUNT_CREATE", ResourceType: "cloud_account", ResourceID: acc.AccountID, RequestID: tc.TraceID,
		}, "deploy", 201, "托管 KMS 加密云账号 "+acc.AccountName)
	}
	return acc, err
}

func (s *Service) ListResourceStacks(ctx context.Context, scope domain.Scope) ([]domain.ResourceStack, error) {
	return s.repo.ListResourceStacks(ctx, scope)
}

func (s *Service) CreateResourceStack(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, st domain.ResourceStack) (domain.ResourceStack, error) {
	st.StackName = strings.TrimSpace(st.StackName)
	if st.StackName == "" {
		return domain.ResourceStack{}, domain.ValidationError("资源栈名称不能为空")
	}
	return s.repo.CreateResourceStack(ctx, scope, st, tc.SubjectID)
}

func (s *Service) ApplyResourceStack(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, stackID string) (domain.ResourceStack, error) {
	outputs := map[string]any{
		"appliedAt": s.repo.NowStr(),
		"appliedBy": tc.Username,
		"state":     "converged",
	}
	st, err := s.repo.ApplyResourceStack(ctx, scope, stackID, outputs, "ACTIVE", "")
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "DEPLOY_STACK_APPLY", ResourceType: "resource_stack", ResourceID: st.StackID, RequestID: tc.TraceID,
		}, "deploy", 200, fmt.Sprintf("编排生效云资源栈 %s (%s)", st.StackName, st.EngineKind))
	}
	return st, err
}

func (s *Service) DestroyResourceStack(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, stackID string) (domain.ResourceStack, error) {
	return s.repo.ApplyResourceStack(ctx, scope, stackID, map[string]any{"destroyedAt": s.repo.NowStr()}, "DESTROYED", "")
}
