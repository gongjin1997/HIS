package store

import (
	"context"
	"strings"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/db"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

// ============================================================================
// Gateway Runtime Extensions: Full Route Snapshot, Batch Grant, Call Logs & Monitor Views
// ============================================================================

type GatewaySnapshotRecord struct {
	Router domain.GatewayRouter
	Route  domain.GatewayRoute
}

// ListAllGatewayRoutesForSnapshot loads all enabled routers+routes across tenants for lock-free atomic.Pointer reload (LiveOps 03.1).
func (r *Repo) ListAllGatewayRoutesForSnapshot(ctx context.Context) ([]GatewaySnapshotRecord, error) {
	rows, err := r.db.Query(ctx,
		`SELECT
		   rtr.tenant_id, rtr.app_id, rtr.router_id, rtr.name, rtr.listen_host, rtr.upstream_url, rtr.rate_limit_qps, rtr.burst, rtr.cb_max_failures, rtr.cb_open_sec, rtr.status,
		   rt.route_id, rt.route_key, rt.name, rt.http_method, rt.path_prefix, rt.upstream_url, rt.auth_mode, rt.allowed_app_ids_json,
		   rt.is_default, rt.strip_prefix, rt.timeout_ms, rt.rate_limit_qps, rt.rate_burst, rt.param_mappings_json, rt.static_headers_json, rt.sandbox_enabled, rt.enabled, rt.status, rt.version
		 FROM gw_routes rt
		 JOIN gw_routers rtr ON rtr.tenant_id = rt.tenant_id AND rtr.app_id = rt.app_id AND rtr.router_id = rt.router_id
		 WHERE rt.enabled = 1 AND rt.status = 'ACTIVE' AND rtr.status = 'ACTIVE'`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []GatewaySnapshotRecord
	for rows.Next() {
		var rec GatewaySnapshotRecord
		var allowedRaw, mappingsRaw, headersRaw string
		var isDef, strip, sandbox, enabled int
		if err := rows.Scan(
			&rec.Router.TenantID, &rec.Router.AppID, &rec.Router.RouterID, &rec.Router.Name, &rec.Router.ListenHost, &rec.Router.UpstreamURL,
			&rec.Router.RateLimitQPS, &rec.Router.Burst, &rec.Router.CBMaxFailures, &rec.Router.CBOpenSec, &rec.Router.Status,
			&rec.Route.RouteID, &rec.Route.RouteKey, &rec.Route.Name, &rec.Route.HTTPMethod, &rec.Route.PathPrefix, &rec.Route.UpstreamURL,
			&rec.Route.AuthMode, &allowedRaw, &isDef, &strip, &rec.Route.TimeoutMs, &rec.Route.RateLimitQPS, &rec.Route.RateBurst,
			&mappingsRaw, &headersRaw, &sandbox, &enabled, &rec.Route.Status, &rec.Route.Version,
		); err != nil {
			return nil, err
		}
		rec.Route.TenantID = rec.Router.TenantID
		rec.Route.AppID = rec.Router.AppID
		rec.Route.RouterID = rec.Router.RouterID
		if rec.Route.RouteKey == "" {
			rec.Route.RouteKey = rec.Route.RouteID
		}
		rec.Route.IsDefault = isDef != 0
		rec.Route.StripPrefix = strip != 0
		rec.Route.SandboxEnabled = sandbox != 0
		rec.Route.Enabled = enabled != 0
		unmarshalJSON(allowedRaw, &rec.Route.AllowedAppIDs)
		unmarshalJSON(mappingsRaw, &rec.Route.ParamMappings)
		rec.Route.StaticHeaders = make(map[string]string)
		unmarshalJSON(headersRaw, &rec.Route.StaticHeaders)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *Repo) UpdateRouterGovernance(ctx context.Context, scope domain.Scope, routerID, upstreamURL string, cbMaxFailures, cbOpenSec int) error {
	if cbMaxFailures <= 0 {
		cbMaxFailures = 5
	}
	if cbOpenSec <= 0 {
		cbOpenSec = 30
	}
	_, err := r.db.Exec(ctx,
		`UPDATE gw_routers SET upstream_url=?, cb_max_failures=?, cb_open_sec=?, updated_at=? WHERE tenant_id=? AND app_id=? AND router_id=?`,
		upstreamURL, cbMaxFailures, cbOpenSec, r.NowStr(), scope.TenantID, scope.AppID, routerID,
	)
	return err
}

func (r *Repo) UpdateRoutePolicyFields(ctx context.Context, scope domain.Scope, routeID, routeKey, httpMethod, authMode string, rateBurst int, sandboxEnabled, enabled bool, paramMappings []domain.ParamMapping, staticHeaders map[string]string, allowedApps []string) error {
	if httpMethod == "" {
		httpMethod = "ANY"
	}
	if authMode == "" {
		authMode = "OIDC_OR_APPKEY"
	}
	if rateBurst < 0 {
		rateBurst = 0
	}
	if staticHeaders == nil {
		staticHeaders = map[string]string{}
	}
	nowStr := r.NowStr()
	return r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE gw_routes
			 SET route_key=?, http_method=?, auth_mode=?, rate_burst=?, sandbox_enabled=?, enabled=?,
			     param_mappings_json=?, static_headers_json=?, allowed_app_ids_json=?, version=version+1, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND route_id=?`,
			routeKey, strings.ToUpper(httpMethod), authMode, rateBurst, boolInt(sandboxEnabled), boolInt(enabled),
			marshalJSON(paramMappings), marshalJSON(staticHeaders), marshalJSON(allowedApps), nowStr,
			scope.TenantID, scope.AppID, routeID,
		); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`UPDATE gw_revisions SET route_version=route_version+1, updated_at=? WHERE tenant_id=? AND app_id=?`,
			nowStr, scope.TenantID, scope.AppID,
		)
		return err
	})
}

func (r *Repo) ListGatewayRoutesDetailed(ctx context.Context, scope domain.Scope, routerID string) ([]domain.GatewayRoute, int64, error) {
	var routeVer int64 = 1
	_ = r.db.QueryRow(ctx, `SELECT route_version FROM gw_revisions WHERE tenant_id=? AND app_id=?`, scope.TenantID, scope.AppID).Scan(&routeVer)

	q := `SELECT tenant_id, app_id, route_id, router_id, route_key, name, http_method, path_prefix, upstream_url, auth_mode,
	             allowed_app_ids_json, is_default, strip_prefix, timeout_ms, rate_limit_qps, rate_burst,
	             param_mappings_json, static_headers_json, sandbox_enabled, enabled, status, version, created_at, updated_at
	      FROM gw_routes WHERE tenant_id=? AND app_id=?`
	args := []any{scope.TenantID, scope.AppID}
	if routerID != "" {
		q += ` AND router_id=?`
		args = append(args, routerID)
	}
	q += ` ORDER BY is_default DESC, created_at ASC`
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, routeVer, err
	}
	defer func() { _ = rows.Close() }()

	var out []domain.GatewayRoute
	for rows.Next() {
		var rt domain.GatewayRoute
		var allowedRaw, mapRaw, hdrRaw, ca, ua string
		var isDef, strip, sandbox, enabled int
		if err := rows.Scan(
			&rt.TenantID, &rt.AppID, &rt.RouteID, &rt.RouterID, &rt.RouteKey, &rt.Name, &rt.HTTPMethod, &rt.PathPrefix, &rt.UpstreamURL, &rt.AuthMode,
			&allowedRaw, &isDef, &strip, &rt.TimeoutMs, &rt.RateLimitQPS, &rt.RateBurst,
			&mapRaw, &hdrRaw, &sandbox, &enabled, &rt.Status, &rt.Version, &ca, &ua,
		); err != nil {
			return nil, routeVer, err
		}
		if rt.RouteKey == "" {
			rt.RouteKey = rt.RouteID
		}
		rt.IsDefault = isDef != 0
		rt.StripPrefix = strip != 0
		rt.SandboxEnabled = sandbox != 0
		rt.Enabled = enabled != 0
		rt.RouteVersion = routeVer
		unmarshalJSON(allowedRaw, &rt.AllowedAppIDs)
		unmarshalJSON(mapRaw, &rt.ParamMappings)
		rt.StaticHeaders = make(map[string]string)
		unmarshalJSON(hdrRaw, &rt.StaticHeaders)
		rt.CreatedAt, rt.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, rt)
	}
	return out, routeVer, rows.Err()
}

func (r *Repo) BatchGrantGatewayRoutes(ctx context.Context, scope domain.Scope, routeIDs []string, targetAppID string) error {
	nowStr := r.NowStr()
	return r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		for _, rid := range routeIDs {
			var raw string
			if err := tx.QueryRow(ctx,
				`SELECT allowed_app_ids_json FROM gw_routes WHERE tenant_id=? AND app_id=? AND route_id=?`,
				scope.TenantID, scope.AppID, rid,
			).Scan(&raw); err != nil {
				continue
			}
			var list []string
			unmarshalJSON(raw, &list)
			found := false
			for _, a := range list {
				if a == targetAppID {
					found = true
					break
				}
			}
			if !found {
				list = append(list, targetAppID)
			}
			if _, err := tx.Exec(ctx,
				`UPDATE gw_routes SET allowed_app_ids_json=?, version=version+1, updated_at=? WHERE tenant_id=? AND app_id=? AND route_id=?`,
				marshalJSON(list), nowStr, scope.TenantID, scope.AppID, rid,
			); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx,
			`UPDATE gw_revisions SET route_version=route_version+1, updated_at=? WHERE tenant_id=? AND app_id=?`,
			nowStr, scope.TenantID, scope.AppID,
		)
		return err
	})
}

func (r *Repo) InsertGatewayCallLog(ctx context.Context, logRec domain.GatewayCallLog) error {
	if logRec.LogID == "" {
		logRec.LogID = id.New("gwlog")
	}
	occ := logRec.OccurredAt
	if occ.IsZero() {
		occ = r.Now()
	}
	occStr := formatTime(occ)
	dayKey := occ.UTC().Format("2006-01-02")
	monthKey := occ.UTC().Format("2006-01")
	errDelta := int64(0)
	if logRec.Outcome != "OK" {
		errDelta = 1
	}

	return r.db.WithScopeTx(ctx, db.Scope{TenantID: logRec.TenantID, AppID: logRec.AppID}, func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO gw_call_logs (tenant_id, app_id, log_id, router_id, route_id, route_key, trace_id, caller_app_id, method, request_path, upstream_code, outcome, latency_ms, error_message, occurred_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			logRec.TenantID, logRec.AppID, logRec.LogID, logRec.RouterID, logRec.RouteID, logRec.RouteKey, logRec.TraceID,
			logRec.CallerAppID, logRec.Method, logRec.RequestPath, logRec.UpstreamCode, logRec.Outcome, logRec.LatencyMs, logRec.ErrorMessage, occStr,
		); err != nil {
			return err
		}
		for _, bk := range [][2]string{{"day", dayKey}, {"month", monthKey}} {
			res, err := tx.Exec(ctx,
				`UPDATE gw_telemetry_samples
				 SET total_requests=total_requests+1, error_requests=error_requests+?, total_latency_ms=total_latency_ms+?, updated_at=?
				 WHERE tenant_id=? AND app_id=? AND router_id=? AND bucket_kind=? AND bucket_key=?`,
				errDelta, logRec.LatencyMs, occStr, logRec.TenantID, logRec.AppID, logRec.RouterID, bk[0], bk[1],
			)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				if _, ierr := tx.Exec(ctx,
					`INSERT INTO gw_telemetry_samples (tenant_id, app_id, router_id, bucket_kind, bucket_key, total_requests, error_requests, total_latency_ms, updated_at)
					 VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?)`,
					logRec.TenantID, logRec.AppID, logRec.RouterID, bk[0], bk[1], errDelta, logRec.LatencyMs, occStr,
				); ierr != nil {
					return ierr
				}
			}
		}
		return nil
	})
}

func (r *Repo) ListGatewayCallLogs(ctx context.Context, scope domain.Scope, routeKey string, limit int) ([]domain.GatewayCallLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT tenant_id, app_id, log_id, router_id, route_id, route_key, trace_id, caller_app_id, method, request_path, upstream_code, outcome, latency_ms, error_message, occurred_at
	      FROM gw_call_logs WHERE tenant_id=? AND app_id=?`
	args := []any{scope.TenantID, scope.AppID}
	if strings.TrimSpace(routeKey) != "" {
		q += ` AND route_key=?`
		args = append(args, strings.TrimSpace(routeKey))
	}
	q += ` ORDER BY occurred_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.GatewayCallLog
	for rows.Next() {
		var l domain.GatewayCallLog
		var occ string
		if err := rows.Scan(&l.TenantID, &l.AppID, &l.LogID, &l.RouterID, &l.RouteID, &l.RouteKey, &l.TraceID, &l.CallerAppID, &l.Method, &l.RequestPath, &l.UpstreamCode, &l.Outcome, &l.LatencyMs, &l.ErrorMessage, &occ); err != nil {
			return nil, err
		}
		l.OccurredAt = parseTime(occ)
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *Repo) ListMonitorViews(ctx context.Context, scope domain.Scope) ([]domain.MonitorView, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, view_id, view_name, layout_json, created_by, created_at, updated_at
		 FROM gw_monitor_views WHERE tenant_id=? AND app_id=? ORDER BY updated_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.MonitorView
	for rows.Next() {
		var v domain.MonitorView
		var lraw, ca, ua string
		if err := rows.Scan(&v.TenantID, &v.AppID, &v.ViewID, &v.ViewName, &lraw, &v.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		v.Layout = make(map[string]any)
		unmarshalJSON(lraw, &v.Layout)
		v.CreatedAt, v.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *Repo) CreateMonitorView(ctx context.Context, scope domain.Scope, name string, layout map[string]any, actorID string) (domain.MonitorView, error) {
	now := r.Now()
	nowStr := formatTime(now)
	vid := id.New("mv")
	if layout == nil {
		layout = map[string]any{}
	}
	v := domain.MonitorView{
		TenantID: scope.TenantID, AppID: scope.AppID, ViewID: vid, ViewName: name,
		Layout: layout, CreatedBy: actorID, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO gw_monitor_views (tenant_id, app_id, view_id, view_name, layout_json, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		scope.TenantID, scope.AppID, vid, name, marshalJSON(layout), actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.MonitorView{}, domain.NewError(domain.ErrAlreadyExists, "MONITOR_VIEW_EXISTS", "监控视图名称已存在", nil)
	}
	return v, err
}
