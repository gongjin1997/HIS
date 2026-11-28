package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/db"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

// ============================================================================
// Domain 8 Repository: Multi-Zone Relays, Host Groups & Real Agent Exec Tasks
// ============================================================================

func (r *Repo) ListExecRelays(ctx context.Context, scope domain.Scope) ([]domain.ExecRelay, error) {
	q := `SELECT tenant_id, app_id, relay_id, parent_relay_id, relay_name, zone, endpoint_url, status, cas_hits, cas_misses, relay_version, last_seen_at, created_at, updated_at
	      FROM exec_relays WHERE tenant_id=?`
	args := []any{scope.TenantID}
	if scope.AppID != "" {
		q += ` AND app_id=?`
		args = append(args, scope.AppID)
	}
	q += ` ORDER BY zone ASC, relay_name ASC`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ExecRelay
	for rows.Next() {
		var rl domain.ExecRelay
		var ls, ca, ua string
		if err := rows.Scan(&rl.TenantID, &rl.AppID, &rl.RelayID, &rl.ParentRelayID, &rl.RelayName, &rl.Zone, &rl.EndpointURL, &rl.Status, &rl.CASHits, &rl.CASMisses, &rl.RelayVersion, &ls, &ca, &ua); err != nil {
			return nil, err
		}
		rl.LastSeenAt, rl.CreatedAt, rl.UpdatedAt = parseTime(ls), parseTime(ca), parseTime(ua)
		out = append(out, rl)
	}
	return out, rows.Err()
}

func (r *Repo) UpsertExecRelay(ctx context.Context, scope domain.Scope, rl domain.ExecRelay) (domain.ExecRelay, error) {
	now := r.Now()
	nowStr := formatTime(now)
	if rl.Zone == "" {
		rl.Zone = "default"
	}
	if rl.Status == "" {
		rl.Status = "ONLINE"
	}
	if rl.RelayVersion == "" {
		rl.RelayVersion = "liveops-relay/1.0.0"
	}
	var out domain.ExecRelay
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var existingID, ca string
		err := tx.QueryRow(ctx,
			`SELECT relay_id, created_at FROM exec_relays WHERE tenant_id=? AND app_id=? AND relay_name=?`,
			scope.TenantID, scope.AppID, rl.RelayName,
		).Scan(&existingID, &ca)
		if err == nil {
			if _, uerr := tx.Exec(ctx,
				`UPDATE exec_relays SET parent_relay_id=?, zone=?, endpoint_url=?, status=?, cas_hits=?, cas_misses=?, relay_version=?, last_seen_at=?, updated_at=?
				 WHERE tenant_id=? AND app_id=? AND relay_id=?`,
				rl.ParentRelayID, rl.Zone, rl.EndpointURL, rl.Status, rl.CASHits, rl.CASMisses, rl.RelayVersion, nowStr, nowStr,
				scope.TenantID, scope.AppID, existingID,
			); uerr != nil {
				return uerr
			}
			rl.TenantID, rl.AppID, rl.RelayID = scope.TenantID, scope.AppID, existingID
			rl.LastSeenAt, rl.CreatedAt, rl.UpdatedAt = now, parseTime(ca), now
			out = rl
			return nil
		}
		rid := id.New("rly")
		if _, ierr := tx.Exec(ctx,
			`INSERT INTO exec_relays (tenant_id, app_id, relay_id, parent_relay_id, relay_name, zone, endpoint_url, status, cas_hits, cas_misses, relay_version, last_seen_at, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			scope.TenantID, scope.AppID, rid, rl.ParentRelayID, rl.RelayName, rl.Zone, rl.EndpointURL, rl.Status, rl.CASHits, rl.CASMisses, rl.RelayVersion, nowStr, nowStr, nowStr,
		); ierr != nil {
			return ierr
		}
		rl.TenantID, rl.AppID, rl.RelayID = scope.TenantID, scope.AppID, rid
		rl.LastSeenAt, rl.CreatedAt, rl.UpdatedAt = now, now, now
		out = rl
		return nil
	})
	return out, err
}

func (r *Repo) ListHostGroups(ctx context.Context, scope domain.Scope) ([]domain.HostGroup, error) {
	q := `SELECT tenant_id, app_id, group_id, name, description, created_at FROM nodes_host_groups WHERE tenant_id=?`
	args := []any{scope.TenantID}
	if scope.AppID != "" {
		q += ` AND app_id=?`
		args = append(args, scope.AppID)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.HostGroup
	for rows.Next() {
		var g domain.HostGroup
		var ca string
		if err := rows.Scan(&g.TenantID, &g.AppID, &g.GroupID, &g.Name, &g.Description, &ca); err != nil {
			return nil, err
		}
		g.CreatedAt = parseTime(ca)
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		func(idx int) {
			mrows, merr := r.db.Query(ctx,
				`SELECT node_id FROM nodes_group_members WHERE tenant_id=? AND app_id=? AND group_id=? ORDER BY added_at ASC`,
				out[idx].TenantID, out[idx].AppID, out[idx].GroupID,
			)
			if merr != nil {
				return
			}
			defer func() { _ = mrows.Close() }()
			for mrows.Next() {
				var nid string
				if err := mrows.Scan(&nid); err == nil {
					out[idx].NodeIDs = append(out[idx].NodeIDs, nid)
				}
			}
		}(i)
	}
	return out, nil
}

func (r *Repo) CreateHostGroup(ctx context.Context, scope domain.Scope, name, desc string, nodeIDs []string) (domain.HostGroup, error) {
	now := r.Now()
	nowStr := formatTime(now)
	gid := id.New("hgrp")
	g := domain.HostGroup{
		TenantID: scope.TenantID, AppID: scope.AppID, GroupID: gid, Name: name, Description: desc, NodeIDs: nodeIDs, CreatedAt: now,
	}
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO nodes_host_groups (tenant_id, app_id, group_id, name, description, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			scope.TenantID, scope.AppID, gid, name, desc, nowStr,
		); err != nil {
			if isUniqueViolation(err) {
				return domain.NewError(domain.ErrAlreadyExists, "HOST_GROUP_EXISTS", "同名主机组已存在", nil)
			}
			return err
		}
		for _, nid := range nodeIDs {
			nid = strings.TrimSpace(nid)
			if nid == "" {
				continue
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO nodes_group_members (tenant_id, app_id, group_id, node_id, added_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
				scope.TenantID, scope.AppID, gid, nid, nowStr,
			); err != nil {
				return err
			}
		}
		return nil
	})
	return g, err
}

func (r *Repo) SetHostGroupMembers(ctx context.Context, scope domain.Scope, groupID string, nodeIDs []string) error {
	nowStr := r.NowStr()
	return r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM nodes_group_members WHERE tenant_id=? AND app_id=? AND group_id=?`, scope.TenantID, scope.AppID, groupID); err != nil {
			return err
		}
		for _, nid := range nodeIDs {
			nid = strings.TrimSpace(nid)
			if nid == "" {
				continue
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO nodes_group_members (tenant_id, app_id, group_id, node_id, added_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
				scope.TenantID, scope.AppID, groupID, nid, nowStr,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Repo) DeleteHostGroup(ctx context.Context, scope domain.Scope, groupID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM nodes_host_groups WHERE tenant_id=? AND app_id=? AND group_id=?`, scope.TenantID, scope.AppID, groupID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("主机组不存在")
	}
	return nil
}

func (r *Repo) UpdateNodeMetrics(ctx context.Context, nodeID, zone, relayID string, metrics domain.HostMetrics) error {
	_, err := r.db.Exec(ctx,
		`UPDATE nodes_registry
		 SET zone=CASE WHEN ?<>'' THEN ? ELSE zone END,
		     relay_id=CASE WHEN ?<>'' THEN ? ELSE relay_id END,
		     metrics_json=?, updated_at=?
		 WHERE node_id=?`,
		zone, zone, relayID, relayID, marshalJSON(metrics), r.NowStr(), nodeID,
	)
	return err
}

func (r *Repo) ListNodesDetailed(ctx context.Context, scope domain.Scope) ([]domain.Node, error) {
	q := `SELECT tenant_id, app_id, node_id, hostname, ip_address, os_arch, agent_version, zone, relay_id, status, labels_json, metrics_json, cred_version, last_seen_at, enrolled_at, updated_at
	      FROM nodes_registry WHERE tenant_id=?`
	args := []any{scope.TenantID}
	if scope.AppID != "" {
		q += ` AND app_id=?`
		args = append(args, scope.AppID)
	}
	q += ` ORDER BY enrolled_at DESC`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Node
	for rows.Next() {
		var n domain.Node
		var st, lraw, mraw, ls, ea, ua string
		if err := rows.Scan(&n.TenantID, &n.AppID, &n.NodeID, &n.Hostname, &n.IPAddress, &n.OSArch, &n.AgentVersion, &n.Zone, &n.RelayID, &st, &lraw, &mraw, &n.CredVersion, &ls, &ea, &ua); err != nil {
			return nil, err
		}
		n.Status = domain.NodeStatus(st)
		n.Labels = make(map[string]string)
		unmarshalJSON(lraw, &n.Labels)
		unmarshalJSON(mraw, &n.Metrics)
		n.LastSeenAt, n.EnrolledAt, n.UpdatedAt = parseTime(ls), parseTime(ea), parseTime(ua)
		out = append(out, n)
	}
	return out, rows.Err()
}

func (r *Repo) GetNodeByID(ctx context.Context, scope domain.Scope, nodeID string) (domain.Node, error) {
	q := `SELECT tenant_id, app_id, node_id, hostname, ip_address, os_arch, agent_version, zone, relay_id, status, labels_json, metrics_json, cred_version, last_seen_at, enrolled_at, updated_at
	      FROM nodes_registry WHERE tenant_id=? AND node_id=?`
	args := []any{scope.TenantID, nodeID}
	if scope.AppID != "" {
		q += ` AND app_id=?`
		args = append(args, scope.AppID)
	}
	var n domain.Node
	var st, lraw, mraw, ls, ea, ua string
	err := r.db.QueryRow(ctx, q, args...).Scan(&n.TenantID, &n.AppID, &n.NodeID, &n.Hostname, &n.IPAddress, &n.OSArch, &n.AgentVersion, &n.Zone, &n.RelayID, &st, &lraw, &mraw, &n.CredVersion, &ls, &ea, &ua)
	if err != nil {
		return domain.Node{}, mapNotFound(err, "节点不存在")
	}
	n.Status = domain.NodeStatus(st)
	n.Labels = make(map[string]string)
	unmarshalJSON(lraw, &n.Labels)
	unmarshalJSON(mraw, &n.Metrics)
	n.LastSeenAt, n.EnrolledAt, n.UpdatedAt = parseTime(ls), parseTime(ea), parseTime(ua)
	return n, nil
}

// ============================================================================
// Real Agent Execution Task Queue (QUEUED -> RUNNING -> SUCCEEDED/FAILED/TIMED_OUT/CANCELLED)
// ============================================================================

func (r *Repo) CreateExecTask(ctx context.Context, scope domain.Scope, task domain.ExecTask) (domain.ExecTask, error) {
	now := r.Now()
	nowStr := formatTime(now)
	if task.ExecTaskID == "" {
		task.ExecTaskID = id.New("ext")
	}
	if task.TimeoutSec <= 0 {
		task.TimeoutSec = 120
	}
	if task.Payload == nil {
		task.Payload = map[string]any{}
	}
	task.TenantID, task.AppID = scope.TenantID, scope.AppID
	task.Status = "QUEUED"
	task.Outputs = map[string]any{}
	task.CreatedAt, task.UpdatedAt = now, now
	if task.Ed25519Sig == "" && r.codec != nil {
		task.Ed25519Sig = r.codec.SignBytes([]byte(task.ExecTaskID + "|" + task.NodeID + "|" + task.TaskKind + "|" + marshalJSON(task.Payload)))
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO exec_tasks (tenant_id, app_id, exec_task_id, node_id, caller_domain, caller_ref_id, task_kind, payload_json, ed25519_sig, status, exit_code, outputs_json, output_log, error_message, timeout_sec, created_by, started_at, finished_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'QUEUED', 0, '{}', '', '', ?, ?, '', '', ?, ?)`,
		task.TenantID, task.AppID, task.ExecTaskID, task.NodeID, task.CallerDomain, task.CallerRefID, task.TaskKind,
		marshalJSON(task.Payload), task.Ed25519Sig, task.TimeoutSec, task.CreatedBy, nowStr, nowStr,
	)
	return task, err
}

// PollNextExecTaskForNode atomically claims the oldest QUEUED task for a verified ONLINE node.
func (r *Repo) PollNextExecTaskForNode(ctx context.Context, node domain.Node) (*domain.ExecTask, error) {
	if node.Status == domain.NodeIsolated || node.Status == domain.NodeRevoked {
		return nil, nil
	}
	now := r.Now()
	nowStr := formatTime(now)
	var claimed *domain.ExecTask
	err := r.db.WithScopeTx(ctx, db.Scope{TenantID: node.TenantID, AppID: node.AppID}, func(ctx context.Context, tx *db.Tx) error {
		var t domain.ExecTask
		var praw, ca string
		err := tx.QueryRow(ctx,
			`SELECT tenant_id, app_id, exec_task_id, node_id, caller_domain, caller_ref_id, task_kind, payload_json, ed25519_sig, timeout_sec, created_by, created_at
			 FROM exec_tasks
			 WHERE tenant_id=? AND app_id=? AND node_id=? AND status='QUEUED'
			 ORDER BY created_at ASC LIMIT 1`,
			node.TenantID, node.AppID, node.NodeID,
		).Scan(&t.TenantID, &t.AppID, &t.ExecTaskID, &t.NodeID, &t.CallerDomain, &t.CallerRefID, &t.TaskKind, &praw, &t.Ed25519Sig, &t.TimeoutSec, &t.CreatedBy, &ca)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		res, err := tx.Exec(ctx,
			`UPDATE exec_tasks SET status='RUNNING', started_at=?, updated_at=? WHERE tenant_id=? AND app_id=? AND exec_task_id=? AND status='QUEUED'`,
			nowStr, nowStr, t.TenantID, t.AppID, t.ExecTaskID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		t.Payload = make(map[string]any)
		unmarshalJSON(praw, &t.Payload)
		t.Status = "RUNNING"
		t.StartedAt = &now
		t.CreatedAt, t.UpdatedAt = parseTime(ca), now
		claimed = &t
		return nil
	})
	return claimed, err
}

func (r *Repo) AppendExecTaskLog(ctx context.Context, node domain.Node, execTaskID, stream, chunk string) error {
	nowStr := r.NowStr()
	if stream == "" {
		stream = "stdout"
	}
	return r.db.WithScopeTx(ctx, db.Scope{TenantID: node.TenantID, AppID: node.AppID}, func(ctx context.Context, tx *db.Tx) error {
		var maxSeq int64
		_ = tx.QueryRow(ctx,
			`SELECT COALESCE(MAX(seq), 0) FROM exec_task_logs WHERE tenant_id=? AND app_id=? AND exec_task_id=?`,
			node.TenantID, node.AppID, execTaskID,
		).Scan(&maxSeq)
		if _, err := tx.Exec(ctx,
			`INSERT INTO exec_task_logs (tenant_id, app_id, exec_task_id, seq, stream, chunk_text, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			node.TenantID, node.AppID, execTaskID, maxSeq+1, stream, chunk, nowStr,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE exec_tasks SET output_log = output_log || ?, updated_at=? WHERE tenant_id=? AND app_id=? AND exec_task_id=?`,
			chunk, nowStr, node.TenantID, node.AppID, execTaskID,
		)
		return err
	})
}

func (r *Repo) CompleteExecTask(ctx context.Context, node domain.Node, execTaskID, status string, exitCode int, outputs map[string]any, outputLog, errMsg string) (domain.ExecTask, error) {
	nowStr := r.NowStr()
	if outputs == nil {
		outputs = map[string]any{}
	}
	err := r.db.WithScopeTx(ctx, db.Scope{TenantID: node.TenantID, AppID: node.AppID}, func(ctx context.Context, tx *db.Tx) error {
		res, err := tx.Exec(ctx,
			`UPDATE exec_tasks
			 SET status=?, exit_code=?, outputs_json=?, output_log=CASE WHEN ?<>'' THEN ? ELSE output_log END, error_message=?, finished_at=?, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND exec_task_id=? AND node_id=? AND status IN ('QUEUED','RUNNING')`,
			status, exitCode, marshalJSON(outputs), outputLog, outputLog, errMsg, nowStr, nowStr,
			node.TenantID, node.AppID, execTaskID, node.NodeID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.ConflictError("EXEC_TASK_ALREADY_TERMINAL", "任务已处于终态或不存在")
		}
		return nil
	})
	if err != nil {
		return domain.ExecTask{}, err
	}
	return r.GetExecTask(ctx, domain.Scope{TenantID: node.TenantID, AppID: node.AppID}, execTaskID)
}

func (r *Repo) GetExecTask(ctx context.Context, scope domain.Scope, execTaskID string) (domain.ExecTask, error) {
	var t domain.ExecTask
	var praw, oraw, sa, fa, ca, ua string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, exec_task_id, node_id, caller_domain, caller_ref_id, task_kind, payload_json, ed25519_sig, status, exit_code, outputs_json, output_log, error_message, timeout_sec, created_by, started_at, finished_at, created_at, updated_at
		 FROM exec_tasks WHERE tenant_id=? AND app_id=? AND exec_task_id=?`,
		scope.TenantID, scope.AppID, execTaskID,
	).Scan(&t.TenantID, &t.AppID, &t.ExecTaskID, &t.NodeID, &t.CallerDomain, &t.CallerRefID, &t.TaskKind, &praw, &t.Ed25519Sig, &t.Status, &t.ExitCode, &oraw, &t.OutputLog, &t.ErrorMessage, &t.TimeoutSec, &t.CreatedBy, &sa, &fa, &ca, &ua)
	if err != nil {
		return domain.ExecTask{}, mapNotFound(err, "执行任务不存在")
	}
	t.Payload, t.Outputs = make(map[string]any), make(map[string]any)
	unmarshalJSON(praw, &t.Payload)
	unmarshalJSON(oraw, &t.Outputs)
	t.StartedAt, t.FinishedAt = parseTimePtr(sa), parseTimePtr(fa)
	t.CreatedAt, t.UpdatedAt = parseTime(ca), parseTime(ua)
	return t, nil
}

func (r *Repo) ListExecTasks(ctx context.Context, scope domain.Scope, nodeID string, limit int) ([]domain.ExecTask, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT tenant_id, app_id, exec_task_id, node_id, caller_domain, caller_ref_id, task_kind, payload_json, ed25519_sig, status, exit_code, outputs_json, output_log, error_message, timeout_sec, created_by, started_at, finished_at, created_at, updated_at
	      FROM exec_tasks WHERE tenant_id=?`
	args := []any{scope.TenantID}
	if scope.AppID != "" {
		q += ` AND app_id=?`
		args = append(args, scope.AppID)
	}
	if strings.TrimSpace(nodeID) != "" {
		q += ` AND node_id=?`
		args = append(args, strings.TrimSpace(nodeID))
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ExecTask
	for rows.Next() {
		var t domain.ExecTask
		var praw, oraw, sa, fa, ca, ua string
		if err := rows.Scan(&t.TenantID, &t.AppID, &t.ExecTaskID, &t.NodeID, &t.CallerDomain, &t.CallerRefID, &t.TaskKind, &praw, &t.Ed25519Sig, &t.Status, &t.ExitCode, &oraw, &t.OutputLog, &t.ErrorMessage, &t.TimeoutSec, &t.CreatedBy, &sa, &fa, &ca, &ua); err != nil {
			return nil, err
		}
		t.Payload, t.Outputs = make(map[string]any), make(map[string]any)
		unmarshalJSON(praw, &t.Payload)
		unmarshalJSON(oraw, &t.Outputs)
		t.StartedAt, t.FinishedAt = parseTimePtr(sa), parseTimePtr(fa)
		t.CreatedAt, t.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, t)
	}
	return out, rows.Err()
}
