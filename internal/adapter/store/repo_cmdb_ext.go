package store

import (
	"context"
	"strings"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/db"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

// ============================================================================
// CMDB Extensions: First-Class Hosts, Module Bindings, Processes, System Users & Dynamic Groups
// ============================================================================

func (r *Repo) UpdateModelPosition(ctx context.Context, scope domain.Scope, modelID string, posX, posY float64) error {
	if posX < -1500 || posX > 1500 || posY < -1500 || posY > 1500 {
		return domain.ValidationError("模型画布坐标必须位于 [-1500, 1500] 区间内")
	}
	res, err := r.db.Exec(ctx,
		`UPDATE assets_models SET position_x=?, position_y=?, updated_at=? WHERE tenant_id=? AND app_id=? AND model_id=?`,
		posX, posY, r.NowStr(), scope.TenantID, scope.AppID, modelID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("CMDB 模型不存在")
	}
	return nil
}

func (r *Repo) ListCMDBHosts(ctx context.Context, scope domain.Scope, keyword string) ([]domain.CMDBHost, error) {
	q := `SELECT tenant_id, app_id, host_id, project_id, host_name, inner_ip, os_arch, os_info, kernel_version,
	             cpu_cores, memory_mb, disk_gb, agent_id, agent_online, security_area_id, custom_attrs, version,
	             last_scanned_at, created_at, updated_at
	      FROM cmdb_hosts WHERE tenant_id=? AND app_id=?`
	args := []any{scope.TenantID, scope.AppID}
	if kw := strings.TrimSpace(keyword); kw != "" {
		q += ` AND (host_name LIKE ? OR inner_ip LIKE ? OR os_info LIKE ?)`
		like := "%" + kw + "%"
		args = append(args, like, like, like)
	}
	q += ` ORDER BY host_name ASC`

	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []domain.CMDBHost
	for rows.Next() {
		var h domain.CMDBHost
		var online int
		var attrsRaw, ls, ca, ua string
		if err := rows.Scan(
			&h.TenantID, &h.AppID, &h.HostID, &h.ProjectID, &h.HostName, &h.InnerIP, &h.OSArch, &h.OSInfo, &h.KernelVersion,
			&h.CPUCores, &h.MemoryMB, &h.DiskGB, &h.AgentID, &online, &h.SecurityAreaID, &attrsRaw, &h.Version,
			&ls, &ca, &ua,
		); err != nil {
			return nil, err
		}
		h.AgentOnline = online != 0
		h.CustomAttrs = make(map[string]any)
		unmarshalJSON(attrsRaw, &h.CustomAttrs)
		h.LastScannedAt = parseTimePtr(ls)
		h.CreatedAt, h.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].ModuleIDs = r.loadHostModuleIDs(ctx, scope, out[i].HostID)
	}
	return out, nil
}

func (r *Repo) loadHostModuleIDs(ctx context.Context, scope domain.Scope, hostID string) []string {
	rows, err := r.db.Query(ctx,
		`SELECT module_inst_id FROM cmdb_host_modules WHERE tenant_id=? AND app_id=? AND host_id=? ORDER BY bound_at ASC`,
		scope.TenantID, scope.AppID, hostID,
	)
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var mid string
		if err := rows.Scan(&mid); err == nil {
			ids = append(ids, mid)
		}
	}
	return ids
}

func (r *Repo) GetCMDBHost(ctx context.Context, scope domain.Scope, hostID string) (domain.CMDBHost, error) {
	var h domain.CMDBHost
	var online int
	var attrsRaw, ls, ca, ua string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, host_id, project_id, host_name, inner_ip, os_arch, os_info, kernel_version,
		        cpu_cores, memory_mb, disk_gb, agent_id, agent_online, security_area_id, custom_attrs, version,
		        last_scanned_at, created_at, updated_at
		 FROM cmdb_hosts WHERE tenant_id=? AND app_id=? AND host_id=?`,
		scope.TenantID, scope.AppID, hostID,
	).Scan(
		&h.TenantID, &h.AppID, &h.HostID, &h.ProjectID, &h.HostName, &h.InnerIP, &h.OSArch, &h.OSInfo, &h.KernelVersion,
		&h.CPUCores, &h.MemoryMB, &h.DiskGB, &h.AgentID, &online, &h.SecurityAreaID, &attrsRaw, &h.Version,
		&ls, &ca, &ua,
	)
	if err != nil {
		return domain.CMDBHost{}, mapNotFound(err, "CMDB 主机不存在")
	}
	h.AgentOnline = online != 0
	h.CustomAttrs = make(map[string]any)
	unmarshalJSON(attrsRaw, &h.CustomAttrs)
	h.LastScannedAt = parseTimePtr(ls)
	h.CreatedAt, h.UpdatedAt = parseTime(ca), parseTime(ua)
	h.ModuleIDs = r.loadHostModuleIDs(ctx, scope, h.HostID)
	return h, nil
}

func (r *Repo) CreateCMDBHost(ctx context.Context, scope domain.Scope, h domain.CMDBHost) (domain.CMDBHost, error) {
	if err := domain.ValidateHostInput(h.HostName, h.InnerIP); err != nil {
		return domain.CMDBHost{}, err
	}
	now := r.Now()
	nowStr := formatTime(now)
	if h.HostID == "" {
		h.HostID = id.New("hst")
	}
	if h.OSArch == "" {
		h.OSArch = "linux/amd64"
	}
	if h.CustomAttrs == nil {
		h.CustomAttrs = map[string]any{}
	}
	h.TenantID, h.AppID = scope.TenantID, scope.AppID
	if h.ProjectID == "" {
		h.ProjectID = scope.ProjectID
	}
	h.Version = 1
	h.CreatedAt, h.UpdatedAt = now, now

	_, err := r.db.Exec(ctx,
		`INSERT INTO cmdb_hosts (tenant_id, app_id, host_id, project_id, host_name, inner_ip, os_arch, os_info, kernel_version,
		 cpu_cores, memory_mb, disk_gb, agent_id, agent_online, security_area_id, custom_attrs, version, last_scanned_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, '', ?, ?)`,
		h.TenantID, h.AppID, h.HostID, h.ProjectID, h.HostName, h.InnerIP, h.OSArch, h.OSInfo, h.KernelVersion,
		h.CPUCores, h.MemoryMB, h.DiskGB, h.AgentID, boolInt(h.AgentOnline), h.SecurityAreaID, marshalJSON(h.CustomAttrs), nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.CMDBHost{}, domain.NewError(domain.ErrAlreadyExists, "HOST_EXISTS", "同应用下主机名或内网 IP 已存在", nil)
	}
	return h, err
}

func (r *Repo) UpdateCMDBHostFacts(ctx context.Context, scope domain.Scope, hostID, osArch, osInfo, kernel string, cpu int, memMB, diskGB int64, agentID string, online bool) (domain.CMDBHost, error) {
	nowStr := r.NowStr()
	res, err := r.db.Exec(ctx,
		`UPDATE cmdb_hosts
		 SET os_arch=CASE WHEN ?<>'' THEN ? ELSE os_arch END,
		     os_info=CASE WHEN ?<>'' THEN ? ELSE os_info END,
		     kernel_version=CASE WHEN ?<>'' THEN ? ELSE kernel_version END,
		     cpu_cores=CASE WHEN ?>0 THEN ? ELSE cpu_cores END,
		     memory_mb=CASE WHEN ?>0 THEN ? ELSE memory_mb END,
		     disk_gb=CASE WHEN ?>0 THEN ? ELSE disk_gb END,
		     agent_id=CASE WHEN ?<>'' THEN ? ELSE agent_id END,
		     agent_online=?, last_scanned_at=?, version=version+1, updated_at=?
		 WHERE tenant_id=? AND app_id=? AND host_id=?`,
		osArch, osArch, osInfo, osInfo, kernel, kernel, cpu, cpu, memMB, memMB, diskGB, diskGB, agentID, agentID,
		boolInt(online), nowStr, nowStr, scope.TenantID, scope.AppID, hostID,
	)
	if err != nil {
		return domain.CMDBHost{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.CMDBHost{}, domain.NotFoundError("CMDB 主机不存在")
	}
	return r.GetCMDBHost(ctx, scope, hostID)
}

func (r *Repo) DeleteCMDBHost(ctx context.Context, scope domain.Scope, hostID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM cmdb_hosts WHERE tenant_id=? AND app_id=? AND host_id=?`, scope.TenantID, scope.AppID, hostID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("CMDB 主机不存在")
	}
	return nil
}

// SetHostModules atomically binds/unbinds CMDB business modules to a host via cmdb_host_modules without ever deleting the host (LiveOps 03.3).
func (r *Repo) SetHostModules(ctx context.Context, scope domain.Scope, hostID string, moduleIDs []string) ([]string, error) {
	nowStr := r.NowStr()
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var exists int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM cmdb_hosts WHERE tenant_id=? AND app_id=? AND host_id=?`, scope.TenantID, scope.AppID, hostID).Scan(&exists); err != nil || exists == 0 {
			return domain.NotFoundError("CMDB 主机不存在")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cmdb_host_modules WHERE tenant_id=? AND app_id=? AND host_id=?`, scope.TenantID, scope.AppID, hostID); err != nil {
			return err
		}
		seen := make(map[string]struct{}, len(moduleIDs))
		for _, mid := range moduleIDs {
			mid = strings.TrimSpace(mid)
			if mid == "" {
				continue
			}
			if _, dup := seen[mid]; dup {
				continue
			}
			seen[mid] = struct{}{}
			if _, err := tx.Exec(ctx,
				`INSERT INTO cmdb_host_modules (tenant_id, app_id, host_id, module_inst_id, bound_at) VALUES (?, ?, ?, ?, ?)`,
				scope.TenantID, scope.AppID, hostID, mid, nowStr,
			); err != nil {
				if isFKViolation(err) {
					return domain.ValidationError("目标业务模块实例不存在或不属于当前应用: " + mid)
				}
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r.loadHostModuleIDs(ctx, scope, hostID), nil
}

func (r *Repo) ReplaceHostDiscovery(ctx context.Context, scope domain.Scope, hostID string, procs []domain.CMDBHostProcess, users []domain.CMDBSystemUser) error {
	nowStr := r.NowStr()
	return r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM cmdb_host_processes WHERE tenant_id=? AND app_id=? AND host_id=?`, scope.TenantID, scope.AppID, hostID); err != nil {
			return err
		}
		for _, p := range procs {
			if _, err := tx.Exec(ctx,
				`INSERT INTO cmdb_host_processes (tenant_id, app_id, host_id, proc_name, pid, listen_port, run_user, cmd_line, status, scanned_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
				scope.TenantID, scope.AppID, hostID, p.ProcName, p.PID, p.ListenPort, p.RunUser, p.CmdLine, p.Status, nowStr,
			); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM cmdb_system_users WHERE tenant_id=? AND app_id=? AND host_id=?`, scope.TenantID, scope.AppID, hostID); err != nil {
			return err
		}
		for _, u := range users {
			if _, err := tx.Exec(ctx,
				`INSERT INTO cmdb_system_users (tenant_id, app_id, host_id, os_username, uid, gid, home_dir, shell, account_kind, scanned_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
				scope.TenantID, scope.AppID, hostID, u.OSUsername, u.UID, u.GID, u.HomeDir, u.Shell, u.AccountKind, nowStr,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Repo) ListHostProcesses(ctx context.Context, scope domain.Scope, hostID string) ([]domain.CMDBHostProcess, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, host_id, proc_name, pid, listen_port, run_user, cmd_line, status, scanned_at
		 FROM cmdb_host_processes WHERE tenant_id=? AND app_id=? AND host_id=? ORDER BY pid ASC`,
		scope.TenantID, scope.AppID, hostID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.CMDBHostProcess
	for rows.Next() {
		var p domain.CMDBHostProcess
		var sa string
		if err := rows.Scan(&p.TenantID, &p.AppID, &p.HostID, &p.ProcName, &p.PID, &p.ListenPort, &p.RunUser, &p.CmdLine, &p.Status, &sa); err != nil {
			return nil, err
		}
		p.ScannedAt = parseTime(sa)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repo) ListHostSystemUsers(ctx context.Context, scope domain.Scope, hostID string) ([]domain.CMDBSystemUser, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, host_id, os_username, uid, gid, home_dir, shell, account_kind, scanned_at
		 FROM cmdb_system_users WHERE tenant_id=? AND app_id=? AND host_id=? ORDER BY uid ASC`,
		scope.TenantID, scope.AppID, hostID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.CMDBSystemUser
	for rows.Next() {
		var u domain.CMDBSystemUser
		var sa string
		if err := rows.Scan(&u.TenantID, &u.AppID, &u.HostID, &u.OSUsername, &u.UID, &u.GID, &u.HomeDir, &u.Shell, &u.AccountKind, &sa); err != nil {
			return nil, err
		}
		u.ScannedAt = parseTime(sa)
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *Repo) ListDynamicGroups(ctx context.Context, scope domain.Scope) ([]domain.DynamicGroup, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, group_id, group_name, target_kind, model_id, conditions_json, description, created_by, created_at, updated_at
		 FROM cmdb_dynamic_groups WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.DynamicGroup
	for rows.Next() {
		var g domain.DynamicGroup
		var condRaw, ca, ua string
		if err := rows.Scan(&g.TenantID, &g.AppID, &g.GroupID, &g.GroupName, &g.TargetKind, &g.ModelID, &condRaw, &g.Description, &g.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		unmarshalJSON(condRaw, &g.Conditions)
		g.CreatedAt, g.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r *Repo) CreateDynamicGroup(ctx context.Context, scope domain.Scope, name, targetKind, modelID, desc string, conds []domain.DynamicCondition, actorID string) (domain.DynamicGroup, error) {
	if err := domain.ValidateDynamicConditions(conds); err != nil {
		return domain.DynamicGroup{}, err
	}
	now := r.Now()
	nowStr := formatTime(now)
	gid := id.New("dgrp")
	if targetKind == "" {
		targetKind = "host"
	}
	g := domain.DynamicGroup{
		TenantID: scope.TenantID, AppID: scope.AppID, GroupID: gid, GroupName: name,
		TargetKind: targetKind, ModelID: modelID, Conditions: conds, Description: desc,
		CreatedBy: actorID, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO cmdb_dynamic_groups (tenant_id, app_id, group_id, group_name, target_kind, model_id, conditions_json, description, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		scope.TenantID, scope.AppID, gid, name, targetKind, modelID, marshalJSON(conds), desc, actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.DynamicGroup{}, domain.NewError(domain.ErrAlreadyExists, "DYNAMIC_GROUP_EXISTS", "动态分组名称已存在", nil)
	}
	return g, err
}

func (r *Repo) DeleteDynamicGroup(ctx context.Context, scope domain.Scope, groupID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM cmdb_dynamic_groups WHERE tenant_id=? AND app_id=? AND group_id=?`, scope.TenantID, scope.AppID, groupID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("动态分组不存在")
	}
	return nil
}
