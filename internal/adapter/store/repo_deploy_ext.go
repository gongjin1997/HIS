package store

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/db"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

// ============================================================================
// Domain 6 Extensions: App Models, DAG Model Groups, Cloud Accounts, Resource Stacks & Pause/Resume
// ============================================================================

func (r *Repo) ListDeployAppModels(ctx context.Context, scope domain.Scope) ([]domain.DeployAppModel, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, model_id, project_id, model_name, model_version, description, params_schema, steps_json, deploy_count, version, created_by, created_at, updated_at
		 FROM deploy_app_models WHERE tenant_id=? AND app_id=? ORDER BY updated_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.DeployAppModel
	for rows.Next() {
		var m domain.DeployAppModel
		var praw, sraw, ca, ua string
		if err := rows.Scan(&m.TenantID, &m.AppID, &m.ModelID, &m.ProjectID, &m.ModelName, &m.ModelVersion, &m.Description, &praw, &sraw, &m.DeployCount, &m.Version, &m.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		unmarshalJSON(praw, &m.ParamsSchema)
		unmarshalJSON(sraw, &m.Steps)
		m.CreatedAt, m.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Repo) CreateDeployAppModel(ctx context.Context, scope domain.Scope, m domain.DeployAppModel, actorID string) (domain.DeployAppModel, error) {
	now := r.Now()
	nowStr := formatTime(now)
	if m.ModelID == "" {
		m.ModelID = id.New("amdl")
	}
	if m.ModelVersion == "" {
		m.ModelVersion = "v1.0"
	}
	m.TenantID, m.AppID, m.CreatedBy = scope.TenantID, scope.AppID, actorID
	if m.ProjectID == "" {
		m.ProjectID = scope.ProjectID
	}
	m.Version = 1
	m.CreatedAt, m.UpdatedAt = now, now
	_, err := r.db.Exec(ctx,
		`INSERT INTO deploy_app_models (tenant_id, app_id, model_id, project_id, model_name, model_version, description, params_schema, steps_json, deploy_count, version, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?, ?)`,
		m.TenantID, m.AppID, m.ModelID, m.ProjectID, m.ModelName, m.ModelVersion, m.Description,
		marshalJSON(m.ParamsSchema), marshalJSON(m.Steps), actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.DeployAppModel{}, domain.NewError(domain.ErrAlreadyExists, "DEPLOY_MODEL_EXISTS", "同名同版本应用部署模型已存在", nil)
	}
	return m, err
}

func (r *Repo) DeleteDeployAppModel(ctx context.Context, scope domain.Scope, modelID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM deploy_app_models WHERE tenant_id=? AND app_id=? AND model_id=?`, scope.TenantID, scope.AppID, modelID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("应用部署模型不存在")
	}
	return nil
}

func (r *Repo) ListDeployModelGroups(ctx context.Context, scope domain.Scope) ([]domain.DeployModelGroup, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, group_id, project_id, group_name, group_version, env_tier, description, nodes_json, edges_json, version, created_by, created_at, updated_at
		 FROM deploy_model_groups WHERE tenant_id=? AND app_id=? ORDER BY updated_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.DeployModelGroup
	for rows.Next() {
		var g domain.DeployModelGroup
		var nraw, eraw, ca, ua string
		if err := rows.Scan(&g.TenantID, &g.AppID, &g.GroupID, &g.ProjectID, &g.GroupName, &g.GroupVersion, &g.EnvTier, &g.Description, &nraw, &eraw, &g.Version, &g.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		unmarshalJSON(nraw, &g.Nodes)
		unmarshalJSON(eraw, &g.Edges)
		g.CreatedAt, g.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r *Repo) GetDeployModelGroup(ctx context.Context, scope domain.Scope, groupID string) (domain.DeployModelGroup, error) {
	var g domain.DeployModelGroup
	var nraw, eraw, ca, ua string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, group_id, project_id, group_name, group_version, env_tier, description, nodes_json, edges_json, version, created_by, created_at, updated_at
		 FROM deploy_model_groups WHERE tenant_id=? AND app_id=? AND group_id=?`,
		scope.TenantID, scope.AppID, groupID,
	).Scan(&g.TenantID, &g.AppID, &g.GroupID, &g.ProjectID, &g.GroupName, &g.GroupVersion, &g.EnvTier, &g.Description, &nraw, &eraw, &g.Version, &g.CreatedBy, &ca, &ua)
	if err != nil {
		return domain.DeployModelGroup{}, mapNotFound(err, "DAG 编排组不存在")
	}
	unmarshalJSON(nraw, &g.Nodes)
	unmarshalJSON(eraw, &g.Edges)
	g.CreatedAt, g.UpdatedAt = parseTime(ca), parseTime(ua)
	return g, nil
}

func (r *Repo) CreateDeployModelGroup(ctx context.Context, scope domain.Scope, g domain.DeployModelGroup, actorID string) (domain.DeployModelGroup, error) {
	if _, err := domain.ValidateGroupDAG(g.Nodes, g.Edges); err != nil {
		return domain.DeployModelGroup{}, err
	}
	now := r.Now()
	nowStr := formatTime(now)
	if g.GroupID == "" {
		g.GroupID = id.New("dgrp")
	}
	if g.GroupVersion == "" {
		g.GroupVersion = "v1.0"
	}
	if g.EnvTier == "" {
		g.EnvTier = "prod"
	}
	g.TenantID, g.AppID, g.CreatedBy = scope.TenantID, scope.AppID, actorID
	if g.ProjectID == "" {
		g.ProjectID = scope.ProjectID
	}
	g.Version = 1
	g.CreatedAt, g.UpdatedAt = now, now
	_, err := r.db.Exec(ctx,
		`INSERT INTO deploy_model_groups (tenant_id, app_id, group_id, project_id, group_name, group_version, env_tier, description, nodes_json, edges_json, version, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		g.TenantID, g.AppID, g.GroupID, g.ProjectID, g.GroupName, g.GroupVersion, g.EnvTier, g.Description,
		marshalJSON(g.Nodes), marshalJSON(g.Edges), actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.DeployModelGroup{}, domain.NewError(domain.ErrAlreadyExists, "MODEL_GROUP_EXISTS", "同名同版本 DAG 编排组已存在", nil)
	}
	return g, err
}

func (r *Repo) DeleteDeployModelGroup(ctx context.Context, scope domain.Scope, groupID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM deploy_model_groups WHERE tenant_id=? AND app_id=? AND group_id=?`, scope.TenantID, scope.AppID, groupID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("DAG 编排组不存在")
	}
	return nil
}

func (r *Repo) ListCloudAccounts(ctx context.Context, scope domain.Scope) ([]domain.CloudAccount, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, account_id, account_name, provider, region, endpoint, status, created_by, created_at, updated_at
		 FROM deploy_cloud_accounts WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.CloudAccount
	for rows.Next() {
		var a domain.CloudAccount
		var ca, ua string
		if err := rows.Scan(&a.TenantID, &a.AppID, &a.AccountID, &a.AccountName, &a.Provider, &a.Region, &a.Endpoint, &a.Status, &a.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		a.CreatedAt, a.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *Repo) CreateCloudAccount(ctx context.Context, scope domain.Scope, name, provider, region, endpoint, credsPlain, actorID string) (domain.CloudAccount, error) {
	now := r.Now()
	nowStr := formatTime(now)
	aid := id.New("cld")
	cipher := ""
	if r.codec != nil && strings.TrimSpace(credsPlain) != "" {
		ct, err := r.codec.Seal([]byte(credsPlain), []byte(scope.TenantID+":"+scope.AppID+":cloud:"+aid))
		if err != nil {
			return domain.CloudAccount{}, err
		}
		cipher = ct
	}
	acc := domain.CloudAccount{
		TenantID: scope.TenantID, AppID: scope.AppID, AccountID: aid, AccountName: name,
		Provider: provider, Region: region, Endpoint: endpoint, CredsCipher: cipher,
		Status: "ACTIVE", CreatedBy: actorID, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO deploy_cloud_accounts (tenant_id, app_id, account_id, account_name, provider, region, endpoint, creds_cipher, status, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'ACTIVE', ?, ?, ?)`,
		scope.TenantID, scope.AppID, aid, name, provider, region, endpoint, cipher, actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.CloudAccount{}, domain.NewError(domain.ErrAlreadyExists, "CLOUD_ACCOUNT_EXISTS", "云账号名称已存在", nil)
	}
	return acc, err
}

func (r *Repo) ListResourceStacks(ctx context.Context, scope domain.Scope) ([]domain.ResourceStack, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, stack_id, project_id, account_id, stack_name, engine_kind, template_body, params_json, outputs_json, status, last_error, version, created_by, created_at, updated_at
		 FROM deploy_resource_stacks WHERE tenant_id=? AND app_id=? ORDER BY updated_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ResourceStack
	for rows.Next() {
		var st domain.ResourceStack
		var praw, oraw, ca, ua string
		if err := rows.Scan(&st.TenantID, &st.AppID, &st.StackID, &st.ProjectID, &st.AccountID, &st.StackName, &st.EngineKind, &st.TemplateBody, &praw, &oraw, &st.Status, &st.LastError, &st.Version, &st.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		st.Params, st.Outputs = make(map[string]any), make(map[string]any)
		unmarshalJSON(praw, &st.Params)
		unmarshalJSON(oraw, &st.Outputs)
		st.CreatedAt, st.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, st)
	}
	return out, rows.Err()
}

func (r *Repo) CreateResourceStack(ctx context.Context, scope domain.Scope, st domain.ResourceStack, actorID string) (domain.ResourceStack, error) {
	if err := domain.ValidateIaCTemplateBody(st.TemplateBody); err != nil {
		return domain.ResourceStack{}, err
	}
	now := r.Now()
	nowStr := formatTime(now)
	if st.StackID == "" {
		st.StackID = id.New("stk")
	}
	if st.EngineKind == "" {
		st.EngineKind = "terraform"
	}
	if st.Params == nil {
		st.Params = map[string]any{}
	}
	st.TenantID, st.AppID, st.CreatedBy = scope.TenantID, scope.AppID, actorID
	if st.ProjectID == "" {
		st.ProjectID = scope.ProjectID
	}
	st.Status = "DRAFT"
	st.Outputs = map[string]any{}
	st.Version = 1
	st.CreatedAt, st.UpdatedAt = now, now
	_, err := r.db.Exec(ctx,
		`INSERT INTO deploy_resource_stacks (tenant_id, app_id, stack_id, project_id, account_id, stack_name, engine_kind, template_body, params_json, outputs_json, status, last_error, version, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '{}', 'DRAFT', '', 1, ?, ?, ?)`,
		st.TenantID, st.AppID, st.StackID, st.ProjectID, st.AccountID, st.StackName, st.EngineKind, st.TemplateBody, marshalJSON(st.Params), actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.ResourceStack{}, domain.NewError(domain.ErrAlreadyExists, "STACK_EXISTS", "同名云资源栈已存在", nil)
	}
	return st, err
}

func (r *Repo) ApplyResourceStack(ctx context.Context, scope domain.Scope, stackID string, outputs map[string]any, status, lastErr string) (domain.ResourceStack, error) {
	nowStr := r.NowStr()
	var out domain.ResourceStack
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.TryAdvisoryLock(ctx, "stack:"+scope.TenantID+":"+scope.AppID+":"+stackID); err != nil {
			return err
		}
		res, err := tx.Exec(ctx,
			`UPDATE deploy_resource_stacks SET status=?, outputs_json=?, last_error=?, version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND stack_id=?`,
			status, marshalJSON(outputs), lastErr, nowStr, scope.TenantID, scope.AppID, stackID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.NotFoundError("云资源栈不存在")
		}
		var praw, oraw, ca, ua string
		if err := tx.QueryRow(ctx,
			`SELECT tenant_id, app_id, stack_id, project_id, account_id, stack_name, engine_kind, template_body, params_json, outputs_json, status, last_error, version, created_by, created_at, updated_at
			 FROM deploy_resource_stacks WHERE tenant_id=? AND app_id=? AND stack_id=?`,
			scope.TenantID, scope.AppID, stackID,
		).Scan(&out.TenantID, &out.AppID, &out.StackID, &out.ProjectID, &out.AccountID, &out.StackName, &out.EngineKind, &out.TemplateBody, &praw, &oraw, &out.Status, &out.LastError, &out.Version, &out.CreatedBy, &ca, &ua); err != nil {
			return err
		}
		out.Params, out.Outputs = make(map[string]any), make(map[string]any)
		unmarshalJSON(praw, &out.Params)
		unmarshalJSON(oraw, &out.Outputs)
		out.CreatedAt, out.UpdatedAt = parseTime(ca), parseTime(ua)
		return nil
	})
	return out, err
}

// PauseDeployJob puts a RUNNING/PENDING job into PAUSED state so no further READY tasks are claimed until resumed.
func (r *Repo) PauseDeployJob(ctx context.Context, scope domain.Scope, jobID, actorID string) (domain.DeployJob, error) {
	nowStr := r.NowStr()
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var curState string
		var seq int64
		if err := tx.QueryRow(ctx, `SELECT state, last_seq FROM deploy_jobs WHERE tenant_id=? AND app_id=? AND job_id=?`, scope.TenantID, scope.AppID, jobID).Scan(&curState, &seq); err != nil {
			return mapNotFound(err, "部署作业不存在")
		}
		if curState != string(domain.JobPending) && curState != string(domain.JobRunning) {
			return domain.ConflictError("JOB_NOT_PAUSABLE", "当前作业状态不允许暂停")
		}
		seq++
		if _, err := tx.Exec(ctx,
			`UPDATE deploy_jobs SET state='PAUSED', version=version+1, last_seq=?, updated_at=? WHERE tenant_id=? AND app_id=? AND job_id=?`,
			seq, nowStr, scope.TenantID, scope.AppID, jobID,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO deploy_timeline (tenant_id, app_id, job_id, seq, event_type, task_id, attempt_no, lease_epoch, message, payload_json, created_at)
			 VALUES (?, ?, ?, ?, 'job.paused', '', 0, 0, ?, '{}', ?)`,
			scope.TenantID, scope.AppID, jobID, seq, "操作员 "+actorID+" 已暂停后续节点派发", nowStr,
		)
		return err
	})
	if err != nil {
		return domain.DeployJob{}, err
	}
	snap, err := r.GetJobSnapshot(ctx, scope, jobID, false)
	return snap.Job, err
}

// ResumeDeployJob resumes a PAUSED job back to RUNNING and records an approval/resume timeline event.
func (r *Repo) ResumeDeployJob(ctx context.Context, scope domain.Scope, jobID, actorID string) (domain.DeployJob, error) {
	nowStr := r.NowStr()
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var curState string
		var seq int64
		if err := tx.QueryRow(ctx, `SELECT state, last_seq FROM deploy_jobs WHERE tenant_id=? AND app_id=? AND job_id=?`, scope.TenantID, scope.AppID, jobID).Scan(&curState, &seq); err != nil {
			return mapNotFound(err, "部署作业不存在")
		}
		if curState != string(domain.JobPaused) {
			return domain.ConflictError("JOB_NOT_PAUSED", "仅已暂停的作业可恢复执行")
		}
		seq++
		if _, err := tx.Exec(ctx,
			`UPDATE deploy_jobs SET state='RUNNING', version=version+1, last_seq=?, updated_at=? WHERE tenant_id=? AND app_id=? AND job_id=?`,
			seq, nowStr, scope.TenantID, scope.AppID, jobID,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO deploy_timeline (tenant_id, app_id, job_id, seq, event_type, task_id, attempt_no, lease_epoch, message, payload_json, created_at)
			 VALUES (?, ?, ?, ?, 'job.resumed', '', 0, 0, ?, '{}', ?)`,
			scope.TenantID, scope.AppID, jobID, seq, "操作员 "+actorID+" 已批准恢复作业执行", nowStr,
		)
		return err
	})
	if err != nil {
		return domain.DeployJob{}, err
	}
	snap, err := r.GetJobSnapshot(ctx, scope, jobID, false)
	return snap.Job, err
}

// AppendDeployTimelineEvent appends a real streaming log or state event atomically to a job's monotonic timeline.
func (r *Repo) AppendDeployTimelineEvent(ctx context.Context, scope domain.Scope, jobID, eventType, taskID, message string, payload map[string]any) (int64, error) {
	nowStr := r.NowStr()
	var nextSeq int64
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var seq int64
		if err := tx.QueryRow(ctx, `SELECT last_seq FROM deploy_jobs WHERE tenant_id=? AND app_id=? AND job_id=?`, scope.TenantID, scope.AppID, jobID).Scan(&seq); err != nil {
			return err
		}
		nextSeq = seq + 1
		if _, err := tx.Exec(ctx,
			`UPDATE deploy_jobs SET last_seq=?, updated_at=? WHERE tenant_id=? AND app_id=? AND job_id=?`,
			nextSeq, nowStr, scope.TenantID, scope.AppID, jobID,
		); err != nil {
			return err
		}
		pStr := "{}"
		if payload != nil {
			if b, merr := json.Marshal(payload); merr == nil {
				pStr = string(b)
			}
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO deploy_timeline (tenant_id, app_id, job_id, seq, event_type, task_id, attempt_no, lease_epoch, message, payload_json, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, 0, 0, ?, ?, ?)`,
			scope.TenantID, scope.AppID, jobID, nextSeq, eventType, taskID, message, pStr, nowStr,
		)
		return err
	})
	return nextSeq, err
}

// SaveEdgeParamMappings attaches explicit upstream-to-downstream parameter mappings on deploy_edges.
func (r *Repo) SaveEdgeParamMappings(ctx context.Context, scope domain.Scope, jobID, fromTaskID, toTaskID string, mappings []domain.ParamMappingRef) error {
	if len(mappings) == 0 {
		return nil
	}
	_, err := r.db.Exec(ctx,
		`UPDATE deploy_edges SET param_mappings_json=? WHERE tenant_id=? AND app_id=? AND job_id=? AND from_task_id=? AND to_task_id=?`,
		marshalJSON(mappings), scope.TenantID, scope.AppID, jobID, fromTaskID, toTaskID,
	)
	return err
}

// PropagateEdgeOutputs injects upstream task outputs into downstream task payloads according to deploy_edges.param_mappings_json.
func (r *Repo) PropagateEdgeOutputs(ctx context.Context, scope domain.Scope, jobID, fromTaskID string, outputs map[string]any) error {
	if len(outputs) == 0 {
		return nil
	}
	return r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		type edgeMap struct {
			toTaskID string
			mappings []domain.ParamMappingRef
		}
		var list []edgeMap
		if err := func() error {
			rows, err := tx.Query(ctx,
				`SELECT to_task_id, param_mappings_json FROM deploy_edges WHERE tenant_id=? AND app_id=? AND job_id=? AND from_task_id=?`,
				scope.TenantID, scope.AppID, jobID, fromTaskID,
			)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var toID, raw string
				if err := rows.Scan(&toID, &raw); err == nil {
					var ms []domain.ParamMappingRef
					unmarshalJSON(raw, &ms)
					if len(ms) > 0 {
						list = append(list, edgeMap{toTaskID: toID, mappings: ms})
					}
				}
			}
			return rows.Err()
		}(); err != nil {
			return err
		}

		for _, em := range list {
			var payloadRaw string
			if err := tx.QueryRow(ctx,
				`SELECT payload_json FROM deploy_tasks WHERE tenant_id=? AND app_id=? AND job_id=? AND task_id=?`,
				scope.TenantID, scope.AppID, jobID, em.toTaskID,
			).Scan(&payloadRaw); err != nil {
				continue
			}
			payload := make(map[string]any)
			unmarshalJSON(payloadRaw, &payload)
			envMap, _ := payload["env"].(map[string]any)
			if envMap == nil {
				envMap = make(map[string]any)
			}
			for _, m := range em.mappings {
				if val, ok := outputs[m.FromOutput]; ok {
					payload[m.ToInput] = val
					envMap[m.ToInput] = val
				}
			}
			payload["env"] = envMap
			if _, err := tx.Exec(ctx,
				`UPDATE deploy_tasks SET payload_json=?, updated_at=? WHERE tenant_id=? AND app_id=? AND job_id=? AND task_id=?`,
				marshalJSON(payload), r.NowStr(), scope.TenantID, scope.AppID, jobID, em.toTaskID,
			); err != nil {
				return err
			}
		}
		return nil
	})
}
