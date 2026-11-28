package store

import (
	"context"
	"strings"
	"time"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/db"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

// ============================================================================
// Domain 5 Repository: IaC Models, K8s Specs, Encrypted Certs, Kitting & M1/M2/M3 Delivery
// ============================================================================

func (r *Repo) ListIaCModels(ctx context.Context, scope domain.Scope) ([]domain.IaCModel, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, iac_model_id, project_id, model_name, source_kind, latest_version, template_body, schema_json, description, version, created_by, created_at, updated_at
		 FROM delivery_iac_models WHERE tenant_id=? AND app_id=? ORDER BY updated_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.IaCModel
	for rows.Next() {
		var m domain.IaCModel
		var sraw, ca, ua string
		if err := rows.Scan(&m.TenantID, &m.AppID, &m.IaCModelID, &m.ProjectID, &m.ModelName, &m.SourceKind, &m.LatestVersion, &m.TemplateBody, &sraw, &m.Description, &m.Version, &m.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		m.Schema = make(map[string]any)
		unmarshalJSON(sraw, &m.Schema)
		m.CreatedAt, m.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r *Repo) UpsertIaCModel(ctx context.Context, scope domain.Scope, name, sourceKind, templateBody, desc string, schema map[string]any, actorID string) (domain.IaCModel, error) {
	if err := domain.ValidateIaCTemplateBody(templateBody); err != nil {
		return domain.IaCModel{}, err
	}
	if sourceKind == "" {
		sourceKind = "iac_ros"
	}
	if schema == nil {
		schema = map[string]any{}
	}
	now := r.Now()
	nowStr := formatTime(now)
	var out domain.IaCModel
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var existingID, curSemver, ca string
		var ver int64
		err := tx.QueryRow(ctx,
			`SELECT iac_model_id, latest_version, version, created_at FROM delivery_iac_models WHERE tenant_id=? AND app_id=? AND model_name=?`,
			scope.TenantID, scope.AppID, name,
		).Scan(&existingID, &curSemver, &ver, &ca)
		if err == nil {
			nextSemver, berr := domain.BumpIaCSemver(curSemver)
			if berr != nil {
				return berr
			}
			ver++
			if _, uerr := tx.Exec(ctx,
				`UPDATE delivery_iac_models SET source_kind=?, latest_version=?, template_body=?, schema_json=?, description=?, version=?, updated_at=?
				 WHERE tenant_id=? AND app_id=? AND iac_model_id=?`,
				sourceKind, nextSemver, templateBody, marshalJSON(schema), desc, ver, nowStr, scope.TenantID, scope.AppID, existingID,
			); uerr != nil {
				return uerr
			}
			out = domain.IaCModel{
				TenantID: scope.TenantID, AppID: scope.AppID, IaCModelID: existingID, ProjectID: scope.ProjectID,
				ModelName: name, SourceKind: sourceKind, LatestVersion: nextSemver, TemplateBody: templateBody,
				Schema: schema, Description: desc, Version: ver, CreatedBy: actorID, CreatedAt: parseTime(ca), UpdatedAt: now,
			}
			return nil
		}
		mid := id.New("iac")
		if _, ierr := tx.Exec(ctx,
			`INSERT INTO delivery_iac_models (tenant_id, app_id, iac_model_id, project_id, model_name, source_kind, latest_version, template_body, schema_json, description, version, created_by, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, 'v1.0.0', ?, ?, ?, 1, ?, ?, ?)`,
			scope.TenantID, scope.AppID, mid, scope.ProjectID, name, sourceKind, templateBody, marshalJSON(schema), desc, actorID, nowStr, nowStr,
		); ierr != nil {
			return ierr
		}
		out = domain.IaCModel{
			TenantID: scope.TenantID, AppID: scope.AppID, IaCModelID: mid, ProjectID: scope.ProjectID,
			ModelName: name, SourceKind: sourceKind, LatestVersion: "v1.0.0", TemplateBody: templateBody,
			Schema: schema, Description: desc, Version: 1, CreatedBy: actorID, CreatedAt: now, UpdatedAt: now,
		}
		return nil
	})
	return out, err
}

func (r *Repo) DeleteIaCModel(ctx context.Context, scope domain.Scope, iacModelID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM delivery_iac_models WHERE tenant_id=? AND app_id=? AND iac_model_id=?`, scope.TenantID, scope.AppID, iacModelID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("IaC 模型不存在")
	}
	return nil
}

func (r *Repo) ListServiceSpecs(ctx context.Context, scope domain.Scope, serviceName string) ([]domain.ServiceSpec, error) {
	q := `SELECT tenant_id, app_id, spec_id, project_id, service_name, template_match, param_prefix,
	             cpu_apply_milli, cpu_limit_milli, mem_apply_mi, mem_limit_mi, replicas, updated_by, created_at, updated_at
	      FROM delivery_service_specs WHERE tenant_id=? AND app_id=?`
	args := []any{scope.TenantID, scope.AppID}
	if strings.TrimSpace(serviceName) != "" {
		q += ` AND service_name=?`
		args = append(args, strings.TrimSpace(serviceName))
	}
	q += ` ORDER BY service_name ASC, param_prefix ASC`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ServiceSpec
	for rows.Next() {
		var s domain.ServiceSpec
		var ca, ua string
		if err := rows.Scan(&s.TenantID, &s.AppID, &s.SpecID, &s.ProjectID, &s.ServiceName, &s.TemplateMatch, &s.ParamPrefix,
			&s.CPUApplyMilli, &s.CPULimitMilli, &s.MemApplyMi, &s.MemLimitMi, &s.Replicas, &s.UpdatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		s.CreatedAt, s.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Repo) UpsertServiceSpec(ctx context.Context, scope domain.Scope, sp domain.ServiceSpec, actorID string) (domain.ServiceSpec, error) {
	if sp.TemplateMatch == "" {
		sp.TemplateMatch = "*"
	}
	if err := sp.Validate(); err != nil {
		return domain.ServiceSpec{}, err
	}
	now := r.Now()
	nowStr := formatTime(now)
	var out domain.ServiceSpec
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var existingID, ca string
		err := tx.QueryRow(ctx,
			`SELECT spec_id, created_at FROM delivery_service_specs WHERE tenant_id=? AND app_id=? AND service_name=? AND template_match=? AND param_prefix=?`,
			scope.TenantID, scope.AppID, sp.ServiceName, sp.TemplateMatch, sp.ParamPrefix,
		).Scan(&existingID, &ca)
		if err == nil {
			if _, uerr := tx.Exec(ctx,
				`UPDATE delivery_service_specs SET cpu_apply_milli=?, cpu_limit_milli=?, mem_apply_mi=?, mem_limit_mi=?, replicas=?, updated_by=?, updated_at=?
				 WHERE tenant_id=? AND app_id=? AND spec_id=?`,
				sp.CPUApplyMilli, sp.CPULimitMilli, sp.MemApplyMi, sp.MemLimitMi, sp.Replicas, actorID, nowStr,
				scope.TenantID, scope.AppID, existingID,
			); uerr != nil {
				return uerr
			}
			sp.TenantID, sp.AppID, sp.SpecID, sp.UpdatedBy = scope.TenantID, scope.AppID, existingID, actorID
			sp.CreatedAt, sp.UpdatedAt = parseTime(ca), now
			out = sp
			return nil
		}
		sid := id.New("spc")
		if _, ierr := tx.Exec(ctx,
			`INSERT INTO delivery_service_specs (tenant_id, app_id, spec_id, project_id, service_name, template_match, param_prefix,
			 cpu_apply_milli, cpu_limit_milli, mem_apply_mi, mem_limit_mi, replicas, updated_by, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			scope.TenantID, scope.AppID, sid, scope.ProjectID, sp.ServiceName, sp.TemplateMatch, sp.ParamPrefix,
			sp.CPUApplyMilli, sp.CPULimitMilli, sp.MemApplyMi, sp.MemLimitMi, sp.Replicas, actorID, nowStr, nowStr,
		); ierr != nil {
			return ierr
		}
		sp.TenantID, sp.AppID, sp.SpecID, sp.ProjectID, sp.UpdatedBy = scope.TenantID, scope.AppID, sid, scope.ProjectID, actorID
		sp.CreatedAt, sp.UpdatedAt = now, now
		out = sp
		return nil
	})
	return out, err
}

func (r *Repo) DeleteServiceSpec(ctx context.Context, scope domain.Scope, specID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM delivery_service_specs WHERE tenant_id=? AND app_id=? AND spec_id=?`, scope.TenantID, scope.AppID, specID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("K8s 规格记录不存在")
	}
	return nil
}

func (r *Repo) ListCertParameters(ctx context.Context, scope domain.Scope, maxDaysRemaining int) ([]domain.CertParameter, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, cert_id, cert_key, subject_cn, issuer_cn, serial_hex, dns_names_json, not_before, expires_at, sha256_thumb, updated_by, created_at, updated_at
		 FROM delivery_cert_parameters WHERE tenant_id=? AND app_id=? ORDER BY expires_at ASC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	now := r.Now()
	var out []domain.CertParameter
	for rows.Next() {
		var c domain.CertParameter
		var dnsRaw, nb, exp, ca, ua string
		if err := rows.Scan(&c.TenantID, &c.AppID, &c.CertID, &c.CertKey, &c.SubjectCN, &c.IssuerCN, &c.SerialHex, &dnsRaw, &nb, &exp, &c.SHA256Thumb, &c.UpdatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		unmarshalJSON(dnsRaw, &c.DNSNames)
		c.NotBefore, c.ExpiresAt = parseTime(nb), parseTime(exp)
		c.CreatedAt, c.UpdatedAt = parseTime(ca), parseTime(ua)
		c.DaysRemaining, c.AlertLevel = domain.ComputeCertAlertLevel(c.ExpiresAt, now)
		if maxDaysRemaining > 0 && c.DaysRemaining > maxDaysRemaining {
			continue
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repo) UpsertCertParameter(ctx context.Context, scope domain.Scope, c domain.CertParameter, actorID string) (domain.CertParameter, error) {
	now := r.Now()
	nowStr := formatTime(now)
	var out domain.CertParameter
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var existingID, ca string
		err := tx.QueryRow(ctx,
			`SELECT cert_id, created_at FROM delivery_cert_parameters WHERE tenant_id=? AND app_id=? AND cert_key=?`,
			scope.TenantID, scope.AppID, c.CertKey,
		).Scan(&existingID, &ca)
		if err == nil {
			if _, uerr := tx.Exec(ctx,
				`UPDATE delivery_cert_parameters SET cert_cipher=?, subject_cn=?, issuer_cn=?, serial_hex=?, dns_names_json=?, not_before=?, expires_at=?, sha256_thumb=?, updated_by=?, updated_at=?
				 WHERE tenant_id=? AND app_id=? AND cert_id=?`,
				c.CertCipher, c.SubjectCN, c.IssuerCN, c.SerialHex, marshalJSON(c.DNSNames), formatTime(c.NotBefore), formatTime(c.ExpiresAt), c.SHA256Thumb, actorID, nowStr,
				scope.TenantID, scope.AppID, existingID,
			); uerr != nil {
				return uerr
			}
			c.TenantID, c.AppID, c.CertID, c.UpdatedBy = scope.TenantID, scope.AppID, existingID, actorID
			c.CreatedAt, c.UpdatedAt = parseTime(ca), now
			c.DaysRemaining, c.AlertLevel = domain.ComputeCertAlertLevel(c.ExpiresAt, now)
			out = c
			return nil
		}
		cid := id.New("crt")
		if _, ierr := tx.Exec(ctx,
			`INSERT INTO delivery_cert_parameters (tenant_id, app_id, cert_id, cert_key, cert_cipher, subject_cn, issuer_cn, serial_hex, dns_names_json, not_before, expires_at, sha256_thumb, updated_by, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			scope.TenantID, scope.AppID, cid, c.CertKey, c.CertCipher, c.SubjectCN, c.IssuerCN, c.SerialHex, marshalJSON(c.DNSNames), formatTime(c.NotBefore), formatTime(c.ExpiresAt), c.SHA256Thumb, actorID, nowStr, nowStr,
		); ierr != nil {
			return ierr
		}
		c.TenantID, c.AppID, c.CertID, c.UpdatedBy = scope.TenantID, scope.AppID, cid, actorID
		c.CreatedAt, c.UpdatedAt = now, now
		c.DaysRemaining, c.AlertLevel = domain.ComputeCertAlertLevel(c.ExpiresAt, now)
		out = c
		return nil
	})
	return out, err
}

func (r *Repo) DeleteCertParameter(ctx context.Context, scope domain.Scope, certID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM delivery_cert_parameters WHERE tenant_id=? AND app_id=? AND cert_id=?`, scope.TenantID, scope.AppID, certID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("证书记录不存在")
	}
	return nil
}

func (r *Repo) ListKittingRulesets(ctx context.Context, scope domain.Scope) ([]domain.KittingRuleset, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, ruleset_id, ruleset_name, rules_json, description, created_by, created_at, updated_at
		 FROM delivery_kitting_rulesets WHERE tenant_id=? AND app_id=? ORDER BY updated_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.KittingRuleset
	for rows.Next() {
		var rs domain.KittingRuleset
		var raw, ca, ua string
		if err := rows.Scan(&rs.TenantID, &rs.AppID, &rs.RulesetID, &rs.RulesetName, &raw, &rs.Description, &rs.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		unmarshalJSON(raw, &rs.Rules)
		rs.CreatedAt, rs.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, rs)
	}
	return out, rows.Err()
}

func (r *Repo) CreateKittingRuleset(ctx context.Context, scope domain.Scope, name, desc string, rules []domain.KittingRule, actorID string) (domain.KittingRuleset, error) {
	now := r.Now()
	nowStr := formatTime(now)
	rid := id.New("kit")
	rs := domain.KittingRuleset{
		TenantID: scope.TenantID, AppID: scope.AppID, RulesetID: rid, RulesetName: name,
		Rules: rules, Description: desc, CreatedBy: actorID, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO delivery_kitting_rulesets (tenant_id, app_id, ruleset_id, ruleset_name, rules_json, description, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		scope.TenantID, scope.AppID, rid, name, marshalJSON(rules), desc, actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.KittingRuleset{}, domain.NewError(domain.ErrAlreadyExists, "KITTING_RULESET_EXISTS", "齐套规则集名称已存在", nil)
	}
	return rs, err
}

func (r *Repo) CreateDeliveryProject(ctx context.Context, scope domain.Scope, proj domain.DeliveryProject, tasks []domain.DeliveryTask) (domain.DeliveryProject, error) {
	now := r.Now()
	nowStr := formatTime(now)
	if proj.DeliveryID == "" {
		proj.DeliveryID = id.New("dlv")
	}
	if proj.ReleaseType == "" {
		proj.ReleaseType = "DEPLOY"
	}
	if proj.EnvTier == "" {
		proj.EnvTier = "prod"
	}
	if !proj.ScheduleMode.Valid() {
		proj.ScheduleMode = domain.ScheduleM2
	}
	if proj.Wizard == nil {
		proj.Wizard = map[string]any{}
	}
	proj.TenantID, proj.AppID = scope.TenantID, scope.AppID
	if proj.ProjectID == "" {
		proj.ProjectID = scope.ProjectID
	}
	proj.Status = "CREATED"
	proj.Version = 1
	proj.CreatedAt, proj.UpdatedAt = now, now

	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO delivery_projects (tenant_id, app_id, delivery_id, project_id, release_name, release_type, release_version, env_tier, schedule_mode, status, orc_ticket_no, wizard_json, frozen_params_json, preflight_json, version, created_by, started_at, finished_at, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'CREATED', ?, ?, '[]', '{}', 1, ?, '', '', ?, ?)`,
			proj.TenantID, proj.AppID, proj.DeliveryID, proj.ProjectID, proj.ReleaseName, proj.ReleaseType, proj.ReleaseVersion, proj.EnvTier, string(proj.ScheduleMode), proj.ORCTicketNo, marshalJSON(proj.Wizard), proj.CreatedBy, nowStr, nowStr,
		); err != nil {
			if isUniqueViolation(err) {
				return domain.NewError(domain.ErrAlreadyExists, "DELIVERY_PROJECT_EXISTS", "同名交付单已存在", nil)
			}
			return err
		}
		for i := range tasks {
			t := &tasks[i]
			t.TenantID, t.AppID, t.DeliveryID = proj.TenantID, proj.AppID, proj.DeliveryID
			if t.TaskID == "" {
				t.TaskID = id.New("dtsk")
			}
			if t.BatchNo <= 0 {
				t.BatchNo = 1
			}
			t.SeqOrder = i + 1
			t.Stage = domain.StageDeploy
			t.Status = "PENDING"
			t.Version = 1
			t.StageResult = map[string]any{}
			t.CreatedAt, t.UpdatedAt = now, now
			if _, err := tx.Exec(ctx,
				`INSERT INTO delivery_tasks (tenant_id, app_id, delivery_id, task_id, service_name, seq_order, batch_no, pause_after, stage, status, target_node_id, deploy_job_id, dialing_url, stage_result_json, error_message, retry_count, next_poll_at, deadline_at, version, started_at, finished_at, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'DEPLOY', 'PENDING', ?, '', ?, '{}', '', 0, '', '', 1, '', '', ?, ?)`,
				t.TenantID, t.AppID, t.DeliveryID, t.TaskID, t.ServiceName, t.SeqOrder, t.BatchNo, boolInt(t.PauseAfter), t.TargetNodeID, t.DialingURL, nowStr, nowStr,
			); err != nil {
				return err
			}
		}
		return nil
	})
	proj.Tasks = tasks
	return proj, err
}

func (r *Repo) ListDeliveryProjects(ctx context.Context, scope domain.Scope) ([]domain.DeliveryProject, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, delivery_id, project_id, release_name, release_type, release_version, env_tier, schedule_mode, status, orc_ticket_no, wizard_json, frozen_params_json, preflight_json, version, created_by, started_at, finished_at, created_at, updated_at
		 FROM delivery_projects WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.DeliveryProject
	for rows.Next() {
		p, err := scanDeliveryProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		tasks, _ := r.ListDeliveryTasks(ctx, scope, out[i].DeliveryID)
		out[i].Tasks = tasks
	}
	return out, nil
}

func (r *Repo) ListActiveDeliveryProjectsGlobal(ctx context.Context) ([]domain.DeliveryProject, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, delivery_id, project_id, release_name, release_type, release_version, env_tier, schedule_mode, status, orc_ticket_no, wizard_json, frozen_params_json, preflight_json, version, created_by, started_at, finished_at, created_at, updated_at
		 FROM delivery_projects WHERE status IN ('DEPLOYING','PREPARING') ORDER BY updated_at ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.DeliveryProject
	for rows.Next() {
		p, err := scanDeliveryProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		tasks, _ := r.ListDeliveryTasks(ctx, domain.Scope{TenantID: out[i].TenantID, AppID: out[i].AppID}, out[i].DeliveryID)
		out[i].Tasks = tasks
	}
	return out, nil
}

func (r *Repo) GetDeliveryProject(ctx context.Context, scope domain.Scope, deliveryID string) (domain.DeliveryProject, error) {
	row := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, delivery_id, project_id, release_name, release_type, release_version, env_tier, schedule_mode, status, orc_ticket_no, wizard_json, frozen_params_json, preflight_json, version, created_by, started_at, finished_at, created_at, updated_at
		 FROM delivery_projects WHERE tenant_id=? AND app_id=? AND delivery_id=?`,
		scope.TenantID, scope.AppID, deliveryID,
	)
	p, err := scanDeliveryProject(row)
	if err != nil {
		return domain.DeliveryProject{}, mapNotFound(err, "交付项目不存在")
	}
	p.Tasks, err = r.ListDeliveryTasks(ctx, scope, deliveryID)
	return p, err
}

type scannableRow interface {
	Scan(dest ...any) error
}

func scanDeliveryProject(row scannableRow) (domain.DeliveryProject, error) {
	var p domain.DeliveryProject
	var mode, wizRaw, frozenRaw, pfRaw, sa, fa, ca, ua string
	if err := row.Scan(
		&p.TenantID, &p.AppID, &p.DeliveryID, &p.ProjectID, &p.ReleaseName, &p.ReleaseType, &p.ReleaseVersion, &p.EnvTier, &mode, &p.Status,
		&p.ORCTicketNo, &wizRaw, &frozenRaw, &pfRaw, &p.Version, &p.CreatedBy, &sa, &fa, &ca, &ua,
	); err != nil {
		return domain.DeliveryProject{}, err
	}
	p.ScheduleMode = domain.DeliveryScheduleMode(mode)
	p.Wizard = make(map[string]any)
	unmarshalJSON(wizRaw, &p.Wizard)
	unmarshalJSON(frozenRaw, &p.FrozenParams)
	if strings.TrimSpace(pfRaw) != "" && pfRaw != "{}" {
		var pf domain.DeliveryPreflightResult
		unmarshalJSON(pfRaw, &pf)
		p.Preflight = &pf
	}
	p.StartedAt, p.FinishedAt = parseTimePtr(sa), parseTimePtr(fa)
	p.CreatedAt, p.UpdatedAt = parseTime(ca), parseTime(ua)
	return p, nil
}

func (r *Repo) ListDeliveryTasks(ctx context.Context, scope domain.Scope, deliveryID string) ([]domain.DeliveryTask, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, delivery_id, task_id, service_name, seq_order, batch_no, pause_after, stage, status,
		        target_node_id, deploy_job_id, dialing_url, stage_result_json, error_message, retry_count,
		        next_poll_at, deadline_at, version, started_at, finished_at, created_at, updated_at
		 FROM delivery_tasks WHERE tenant_id=? AND app_id=? AND delivery_id=? ORDER BY batch_no ASC, seq_order ASC`,
		scope.TenantID, scope.AppID, deliveryID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.DeliveryTask
	for rows.Next() {
		var t domain.DeliveryTask
		var pause int
		var stg, resRaw, np, dl, sa, fa, ca, ua string
		if err := rows.Scan(
			&t.TenantID, &t.AppID, &t.DeliveryID, &t.TaskID, &t.ServiceName, &t.SeqOrder, &t.BatchNo, &pause, &stg, &t.Status,
			&t.TargetNodeID, &t.DeployJobID, &t.DialingURL, &resRaw, &t.ErrorMessage, &t.RetryCount,
			&np, &dl, &t.Version, &sa, &fa, &ca, &ua,
		); err != nil {
			return nil, err
		}
		t.PauseAfter = pause != 0
		t.Stage = domain.DeliveryStage(stg)
		t.StageResult = make(map[string]any)
		unmarshalJSON(resRaw, &t.StageResult)
		t.NextPollAt, t.DeadlineAt = parseTimePtr(np), parseTimePtr(dl)
		t.StartedAt, t.FinishedAt = parseTimePtr(sa), parseTimePtr(fa)
		t.CreatedAt, t.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *Repo) SaveDeliveryPreflight(ctx context.Context, scope domain.Scope, deliveryID string, pf domain.DeliveryPreflightResult) error {
	_, err := r.db.Exec(ctx,
		`UPDATE delivery_projects SET preflight_json=?, updated_at=? WHERE tenant_id=? AND app_id=? AND delivery_id=?`,
		marshalJSON(pf), r.NowStr(), scope.TenantID, scope.AppID, deliveryID,
	)
	return err
}

func (r *Repo) StartDeliveryProject(ctx context.Context, scope domain.Scope, deliveryID, orcTicketNo string, frozen []domain.ResolvedParam) (domain.DeliveryProject, error) {
	nowStr := r.NowStr()
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		res, err := tx.Exec(ctx,
			`UPDATE delivery_projects
			 SET status='DEPLOYING', orc_ticket_no=CASE WHEN ?<>'' THEN ? ELSE orc_ticket_no END,
			     frozen_params_json=?, started_at=CASE WHEN started_at='' THEN ? ELSE started_at END,
			     version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=? AND status IN ('CREATED','PREPARING','PAUSED')`,
			orcTicketNo, orcTicketNo, marshalJSON(frozen), nowStr, nowStr, scope.TenantID, scope.AppID, deliveryID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.ConflictError("DELIVERY_STATE_INVALID", "交付单当前状态不允许启动")
		}
		return nil
	})
	if err != nil {
		return domain.DeliveryProject{}, err
	}
	return r.GetDeliveryProject(ctx, scope, deliveryID)
}

func (r *Repo) UpdateDeliveryTaskProgress(ctx context.Context, scope domain.Scope, deliveryID, taskID string, stage domain.DeliveryStage, status, deployJobID, errMsg string, stageResult map[string]any, nextPollAt *time.Time) error {
	now := r.Now()
	nowStr := formatTime(now)
	return r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		finStr := ""
		if status == "SUCCEEDED" || status == "FAILED" || status == "CANCELLED" {
			finStr = nowStr
		}
		if _, err := tx.Exec(ctx,
			`UPDATE delivery_tasks
			 SET stage=?, status=?, deploy_job_id=CASE WHEN ?<>'' THEN ? ELSE deploy_job_id END,
			     stage_result_json=?, error_message=?, next_poll_at=?,
			     started_at=CASE WHEN started_at='' THEN ? ELSE started_at END,
			     finished_at=CASE WHEN ?<>'' THEN ? ELSE finished_at END,
			     version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=? AND task_id=?`,
			string(stage), status, deployJobID, deployJobID, marshalJSON(stageResult), errMsg, formatTimePtr(nextPollAt),
			nowStr, finStr, finStr, nowStr, scope.TenantID, scope.AppID, deliveryID, taskID,
		); err != nil {
			return err
		}
		// Recompute parent project status inside same transaction.
		var tasks []domain.DeliveryTask
		if err := func() error {
			rows, err := tx.Query(ctx, `SELECT status FROM delivery_tasks WHERE tenant_id=? AND app_id=? AND delivery_id=?`, scope.TenantID, scope.AppID, deliveryID)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var st string
				if err := rows.Scan(&st); err == nil {
					tasks = append(tasks, domain.DeliveryTask{Status: st})
				}
			}
			return rows.Err()
		}(); err != nil {
			return err
		}
		projStatus := domain.ReduceDeliveryProjectStatus(tasks)
		projFin := ""
		if projStatus == "SUCCEEDED" || projStatus == "FAILED" || projStatus == "CANCELLED" {
			projFin = nowStr
		}
		_, err := tx.Exec(ctx,
			`UPDATE delivery_projects SET status=?, finished_at=CASE WHEN ?<>'' THEN ? ELSE finished_at END, version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=?`,
			projStatus, projFin, projFin, nowStr, scope.TenantID, scope.AppID, deliveryID,
		)
		return err
	})
}

func (r *Repo) ResumeDeliveryProject(ctx context.Context, scope domain.Scope, deliveryID string) (domain.DeliveryProject, error) {
	nowStr := r.NowStr()
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		// Release PAUSED tasks back to SUCCEEDED (if pause_after hit after completion) or PENDING
		if _, err := tx.Exec(ctx,
			`UPDATE delivery_tasks SET status='SUCCEEDED', pause_after=0, finished_at=?, version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=? AND status='PAUSED'`,
			nowStr, nowStr, scope.TenantID, scope.AppID, deliveryID,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE delivery_projects SET status='DEPLOYING', version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=? AND status='PAUSED'`,
			nowStr, scope.TenantID, scope.AppID, deliveryID,
		)
		return err
	})
	if err != nil {
		return domain.DeliveryProject{}, err
	}
	return r.GetDeliveryProject(ctx, scope, deliveryID)
}

func (r *Repo) CancelDeliveryProject(ctx context.Context, scope domain.Scope, deliveryID string) (domain.DeliveryProject, error) {
	nowStr := r.NowStr()
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE delivery_tasks SET status='CANCELLED', finished_at=?, version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=? AND status IN ('PENDING','RUNNING','POLLING','PAUSED')`,
			nowStr, nowStr, scope.TenantID, scope.AppID, deliveryID,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE delivery_projects SET status='CANCELLED', finished_at=?, version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=?`,
			nowStr, nowStr, scope.TenantID, scope.AppID, deliveryID,
		)
		return err
	})
	if err != nil {
		return domain.DeliveryProject{}, err
	}
	return r.GetDeliveryProject(ctx, scope, deliveryID)
}

func (r *Repo) RetryDeliveryTask(ctx context.Context, scope domain.Scope, deliveryID, taskID string) (domain.DeliveryProject, error) {
	nowStr := r.NowStr()
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		res, err := tx.Exec(ctx,
			`UPDATE delivery_tasks SET status='PENDING', stage='DEPLOY', error_message='', retry_count=retry_count+1, finished_at='', version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=? AND task_id=? AND status IN ('FAILED','CANCELLED')`,
			nowStr, scope.TenantID, scope.AppID, deliveryID, taskID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.ConflictError("DELIVERY_TASK_NOT_RETRYABLE", "仅失败或已取消的服务任务可重试")
		}
		_, err = tx.Exec(ctx,
			`UPDATE delivery_projects SET status='DEPLOYING', finished_at='', version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND delivery_id=?`,
			nowStr, scope.TenantID, scope.AppID, deliveryID,
		)
		return err
	})
	if err != nil {
		return domain.DeliveryProject{}, err
	}
	return r.GetDeliveryProject(ctx, scope, deliveryID)
}
