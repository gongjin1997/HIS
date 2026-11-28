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
// IAM Governance Extensions: Dictionaries, ORC Change Tickets & Role/User Controls
// ============================================================================

func (r *Repo) ListDictionaries(ctx context.Context, tenantID, group string) ([]domain.Dictionary, error) {
	q := `SELECT tenant_id, dict_id, dict_group, dict_key, dict_value, extra_json, description, updated_by, created_at, updated_at
	      FROM iam_dictionaries WHERE tenant_id=?`
	args := []any{tenantID}
	if strings.TrimSpace(group) != "" {
		q += ` AND dict_group=?`
		args = append(args, strings.TrimSpace(group))
	}
	q += ` ORDER BY dict_group ASC, dict_key ASC`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Dictionary
	for rows.Next() {
		var d domain.Dictionary
		var extraRaw, ca, ua string
		if err := rows.Scan(&d.TenantID, &d.DictID, &d.DictGroup, &d.DictKey, &d.DictValue, &extraRaw, &d.Description, &d.UpdatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		d.Extra = make(map[string]any)
		unmarshalJSON(extraRaw, &d.Extra)
		d.CreatedAt, d.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Repo) UpsertDictionary(ctx context.Context, tenantID, group, key, value, desc string, extra map[string]any, actorID string) (domain.Dictionary, error) {
	now := r.Now()
	nowStr := formatTime(now)
	if extra == nil {
		extra = map[string]any{}
	}
	var out domain.Dictionary
	err := r.db.WithScopeTx(ctx, db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *db.Tx) error {
		var existingID, ca string
		err := tx.QueryRow(ctx,
			`SELECT dict_id, created_at FROM iam_dictionaries WHERE tenant_id=? AND dict_group=? AND dict_key=?`,
			tenantID, group, key,
		).Scan(&existingID, &ca)
		if err == nil {
			if _, uerr := tx.Exec(ctx,
				`UPDATE iam_dictionaries SET dict_value=?, extra_json=?, description=?, updated_by=?, updated_at=? WHERE tenant_id=? AND dict_id=?`,
				value, marshalJSON(extra), desc, actorID, nowStr, tenantID, existingID,
			); uerr != nil {
				return uerr
			}
			out = domain.Dictionary{
				TenantID: tenantID, DictID: existingID, DictGroup: group, DictKey: key, DictValue: value,
				Extra: extra, Description: desc, UpdatedBy: actorID, CreatedAt: parseTime(ca), UpdatedAt: now,
			}
			return nil
		}
		did := id.New("dict")
		if _, ierr := tx.Exec(ctx,
			`INSERT INTO iam_dictionaries (tenant_id, dict_id, dict_group, dict_key, dict_value, extra_json, description, updated_by, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			tenantID, did, group, key, value, marshalJSON(extra), desc, actorID, nowStr, nowStr,
		); ierr != nil {
			return ierr
		}
		out = domain.Dictionary{
			TenantID: tenantID, DictID: did, DictGroup: group, DictKey: key, DictValue: value,
			Extra: extra, Description: desc, UpdatedBy: actorID, CreatedAt: now, UpdatedAt: now,
		}
		return nil
	})
	return out, err
}

func (r *Repo) DeleteDictionary(ctx context.Context, tenantID, dictID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM iam_dictionaries WHERE tenant_id=? AND dict_id=?`, tenantID, dictID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("数据字典项不存在")
	}
	return nil
}

func (r *Repo) ListORCTickets(ctx context.Context, tenantID, status string) ([]domain.ORCTicket, error) {
	q := `SELECT tenant_id, ticket_id, ticket_no, title, target_env, risk_level, status, valid_from, valid_until, requester, approver, approved_at, reject_reason, created_at, updated_at
	      FROM iam_orc_tickets WHERE tenant_id=?`
	args := []any{tenantID}
	if strings.TrimSpace(status) != "" {
		q += ` AND status=?`
		args = append(args, strings.TrimSpace(status))
	}
	q += ` ORDER BY created_at DESC`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ORCTicket
	for rows.Next() {
		var t domain.ORCTicket
		var vf, vu, aa, ca, ua string
		if err := rows.Scan(&t.TenantID, &t.TicketID, &t.TicketNo, &t.Title, &t.TargetEnv, &t.RiskLevel, &t.Status, &vf, &vu, &t.Requester, &t.Approver, &aa, &t.RejectReason, &ca, &ua); err != nil {
			return nil, err
		}
		t.ValidFrom, t.ValidUntil = parseTime(vf), parseTime(vu)
		t.ApprovedAt = parseTimePtr(aa)
		t.CreatedAt, t.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *Repo) CreateORCTicket(ctx context.Context, tenantID, ticketNo, title, targetEnv, riskLevel, requester string, validFrom, validUntil time.Time) (domain.ORCTicket, error) {
	now := r.Now()
	nowStr := formatTime(now)
	tid := id.New("orc")
	if strings.TrimSpace(ticketNo) == "" {
		ticketNo = "CHG-" + now.Format("20060102") + "-" + strings.ToUpper(tid[len(tid)-6:])
	}
	if targetEnv == "" {
		targetEnv = "prod"
	}
	if riskLevel == "" {
		riskLevel = "MEDIUM"
	}
	t := domain.ORCTicket{
		TenantID: tenantID, TicketID: tid, TicketNo: ticketNo, Title: title,
		TargetEnv: targetEnv, RiskLevel: riskLevel, Status: "PENDING",
		ValidFrom: validFrom.UTC(), ValidUntil: validUntil.UTC(),
		Requester: requester, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO iam_orc_tickets (tenant_id, ticket_id, ticket_no, title, target_env, risk_level, status, valid_from, valid_until, requester, approver, approved_at, reject_reason, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 'PENDING', ?, ?, ?, '', '', '', ?, ?)`,
		tenantID, tid, ticketNo, title, targetEnv, riskLevel, formatTime(validFrom), formatTime(validUntil), requester, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.ORCTicket{}, domain.NewError(domain.ErrAlreadyExists, "ORC_TICKET_EXISTS", "变更工单号已存在", nil)
	}
	return t, err
}

func (r *Repo) DecideORCTicket(ctx context.Context, tenantID, ticketID, status, approver, rejectReason string) (domain.ORCTicket, error) {
	now := r.Now()
	nowStr := formatTime(now)
	var out domain.ORCTicket
	err := r.db.WithScopeTx(ctx, db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *db.Tx) error {
		res, err := tx.Exec(ctx,
			`UPDATE iam_orc_tickets SET status=?, approver=?, approved_at=?, reject_reason=?, updated_at=? WHERE tenant_id=? AND ticket_id=?`,
			status, approver, nowStr, rejectReason, nowStr, tenantID, ticketID,
		)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return domain.NotFoundError("ORC 变更工单不存在")
		}
		var vf, vu, aa, ca, ua string
		if err := tx.QueryRow(ctx,
			`SELECT tenant_id, ticket_id, ticket_no, title, target_env, risk_level, status, valid_from, valid_until, requester, approver, approved_at, reject_reason, created_at, updated_at
			 FROM iam_orc_tickets WHERE tenant_id=? AND ticket_id=?`,
			tenantID, ticketID,
		).Scan(&out.TenantID, &out.TicketID, &out.TicketNo, &out.Title, &out.TargetEnv, &out.RiskLevel, &out.Status, &vf, &vu, &out.Requester, &out.Approver, &aa, &out.RejectReason, &ca, &ua); err != nil {
			return err
		}
		out.ValidFrom, out.ValidUntil = parseTime(vf), parseTime(vu)
		out.ApprovedAt = parseTimePtr(aa)
		out.CreatedAt, out.UpdatedAt = parseTime(ca), parseTime(ua)
		return nil
	})
	return out, err
}

func (r *Repo) GetORCTicketByNo(ctx context.Context, tenantID, ticketNo string) (*domain.ORCTicket, error) {
	var t domain.ORCTicket
	var vf, vu, aa, ca, ua string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, ticket_id, ticket_no, title, target_env, risk_level, status, valid_from, valid_until, requester, approver, approved_at, reject_reason, created_at, updated_at
		 FROM iam_orc_tickets WHERE tenant_id=? AND ticket_no=?`,
		tenantID, ticketNo,
	).Scan(&t.TenantID, &t.TicketID, &t.TicketNo, &t.Title, &t.TargetEnv, &t.RiskLevel, &t.Status, &vf, &vu, &t.Requester, &t.Approver, &aa, &t.RejectReason, &ca, &ua)
	if err != nil {
		return nil, mapNotFound(err, "ORC 变更工单不存在")
	}
	t.ValidFrom, t.ValidUntil = parseTime(vf), parseTime(vu)
	t.ApprovedAt = parseTimePtr(aa)
	t.CreatedAt, t.UpdatedAt = parseTime(ca), parseTime(ua)
	return &t, nil
}

func (r *Repo) UnlockUser(ctx context.Context, tenantID, userID string) error {
	nowStr := r.NowStr()
	res, err := r.db.Exec(ctx,
		`UPDATE iam_users SET status='ACTIVE', failed_attempts=0, locked_until='', updated_at=? WHERE tenant_id=? AND user_id=?`,
		nowStr, tenantID, userID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("用户不存在")
	}
	return nil
}

func (r *Repo) UpdateUserPasswordHash(ctx context.Context, tenantID, userID, newHash string) error {
	nowStr := r.NowStr()
	res, err := r.db.Exec(ctx,
		`UPDATE iam_users SET password_hash=?, updated_at=? WHERE tenant_id=? AND user_id=?`,
		newHash, nowStr, tenantID, userID,
	)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("用户不存在")
	}
	return nil
}

// AssignUserRoles atomically replaces a user's tenant roles and bumps scope_version for immediate RBAC propagation.
func (r *Repo) AssignUserRoles(ctx context.Context, tenantID, userID string, roleIDs []string) error {
	nowStr := r.NowStr()
	return r.db.WithScopeTx(ctx, db.Scope{TenantID: tenantID}, func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM iam_user_roles WHERE tenant_id=? AND user_id=?`, tenantID, userID); err != nil {
			return err
		}
		for _, rid := range roleIDs {
			if strings.TrimSpace(rid) == "" {
				continue
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO iam_user_roles (user_id, role_id, tenant_id, app_id, project_id, created_at) VALUES (?, ?, ?, '', '', ?)`,
				userID, rid, tenantID, nowStr,
			); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx,
			`UPDATE iam_scope_versions SET scope_version=scope_version+1, updated_at=? WHERE tenant_id=?`,
			nowStr, tenantID,
		)
		return err
	})
}

func (r *Repo) ListPermissions(ctx context.Context) ([]domain.Permission, error) {
	rows, err := r.db.Query(ctx, `SELECT perm_code, domain, name, description FROM iam_perms ORDER BY domain ASC, perm_code ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Permission
	for rows.Next() {
		var p domain.Permission
		if err := rows.Scan(&p.PermCode, &p.Domain, &p.Name, &p.Description); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
