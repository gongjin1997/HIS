package gateway

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kinstall/kinstall/internal/adapter/store"
	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/breaker"
	"github.com/kinstall/kinstall/pkg/platform/ratelimit"
)

// RouteSnapshot is an immutable, lock-free snapshot swapped atomically via atomic.Pointer (LiveOps 03.1).
type RouteSnapshot struct {
	LoadedAt   time.Time
	ByKey      map[string]store.GatewaySnapshotRecord // key: tenantID + ":" + routeKey (and bare routeKey fallback)
	ByRouteKey map[string]store.GatewaySnapshotRecord
	All        []store.GatewaySnapshotRecord
}

var (
	globalSnapshot atomic.Pointer[RouteSnapshot]
	globalGCRA     = ratelimit.NewGCRALimiter()
	globalBreaker  = breaker.NewRegistry()
)

func (s *Service) Limiter() *ratelimit.GCRALimiter { return globalGCRA }
func (s *Service) Breakers() *breaker.Registry     { return globalBreaker }

// ReloadSnapshot rebuilds the lock-free routing table from the authoritative store.
func (s *Service) ReloadSnapshot(ctx context.Context) (*RouteSnapshot, error) {
	recs, err := s.repo.ListAllGatewayRoutesForSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	snap := &RouteSnapshot{
		LoadedAt:   s.repo.Now(),
		ByKey:      make(map[string]store.GatewaySnapshotRecord, len(recs)),
		ByRouteKey: make(map[string]store.GatewaySnapshotRecord, len(recs)),
		All:        recs,
	}
	for _, r := range recs {
		k := r.Route.TenantID + ":" + r.Route.RouteKey
		snap.ByKey[k] = r
		snap.ByRouteKey[r.Route.RouteKey] = r
	}
	globalSnapshot.Store(snap)
	return snap, nil
}

// MatchRoute performs O(1) lock-free lookup by (tenantID, routeKey).
func (s *Service) MatchRoute(ctx context.Context, tenantID, routeKey string) (store.GatewaySnapshotRecord, bool) {
	snap := globalSnapshot.Load()
	if snap == nil {
		var err error
		snap, err = s.ReloadSnapshot(ctx)
		if err != nil || snap == nil {
			return store.GatewaySnapshotRecord{}, false
		}
	}
	if rec, ok := snap.ByKey[tenantID+":"+routeKey]; ok {
		return rec, true
	}
	if rec, ok := snap.ByRouteKey[routeKey]; ok && (tenantID == "" || rec.Route.TenantID == tenantID) {
		return rec, true
	}
	return store.GatewaySnapshotRecord{}, false
}

func (s *Service) ListRoutesDetailed(ctx context.Context, scope domain.Scope, routerID string) ([]domain.GatewayRoute, int64, error) {
	return s.repo.ListGatewayRoutesDetailed(ctx, scope, routerID)
}

func (s *Service) CreateRouteFull(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, in struct {
	RouterID       string
	RouteKey       string
	Name           string
	HTTPMethod     string
	PathPrefix     string
	UpstreamURL    string
	AuthMode       string
	AllowedAppIDs  []string
	IsDefault      bool
	StripPrefix    bool
	TimeoutMs      int
	RateLimitQPS   int
	RateBurst      int
	ParamMappings  []domain.ParamMapping
	StaticHeaders  map[string]string
	SandboxEnabled bool
}) (domain.GatewayRoute, error) {
	rt, err := s.CreateRoute(ctx, tc, scope, in.RouterID, in.Name, in.PathPrefix, in.UpstreamURL, in.IsDefault, in.StripPrefix, in.TimeoutMs, in.RateLimitQPS)
	if err != nil {
		return rt, err
	}
	rk := strings.TrimSpace(in.RouteKey)
	if rk == "" {
		rk = rt.RouteID
	}
	if err := s.repo.UpdateRoutePolicyFields(ctx, scope, rt.RouteID, rk, in.HTTPMethod, in.AuthMode, in.RateBurst, in.SandboxEnabled, true, in.ParamMappings, in.StaticHeaders, in.AllowedAppIDs); err != nil {
		return rt, err
	}
	_, _ = s.ReloadSnapshot(ctx)
	rt.RouteKey = rk
	rt.HTTPMethod = in.HTTPMethod
	rt.AuthMode = in.AuthMode
	rt.RateBurst = in.RateBurst
	rt.SandboxEnabled = in.SandboxEnabled
	rt.Enabled = true
	rt.ParamMappings = in.ParamMappings
	rt.StaticHeaders = in.StaticHeaders
	rt.AllowedAppIDs = in.AllowedAppIDs
	return rt, nil
}

func (s *Service) BatchGrantRoutes(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, routeIDs []string, targetAppID string) error {
	if len(routeIDs) == 0 || strings.TrimSpace(targetAppID) == "" {
		return domain.ValidationError("路由列表与目标应用 ID 不能为空")
	}
	err := s.repo.BatchGrantGatewayRoutes(ctx, scope, routeIDs, strings.TrimSpace(targetAppID))
	if err == nil {
		_, _ = s.ReloadSnapshot(ctx)
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "GW_ROUTE_BATCH_GRANT", ResourceType: "gateway_route", ResourceID: targetAppID, RequestID: tc.TraceID,
		}, "gateway", 200, fmt.Sprintf("批量授权应用 %s 访问 %d 条动态路由", targetAppID, len(routeIDs)))
	}
	return err
}

func (s *Service) RecordCallLog(ctx context.Context, rec domain.GatewayCallLog) error {
	return s.repo.InsertGatewayCallLog(ctx, rec)
}

func (s *Service) ListCallLogs(ctx context.Context, scope domain.Scope, routeKey string, limit int) ([]domain.GatewayCallLog, error) {
	return s.repo.ListGatewayCallLogs(ctx, scope, routeKey, limit)
}

func (s *Service) GetTelemetrySummary(ctx context.Context, scope domain.Scope, routeKey string) (domain.GatewayTelemetrySummary, error) {
	logs, err := s.repo.ListGatewayCallLogs(ctx, scope, routeKey, 500)
	if err != nil {
		return domain.GatewayTelemetrySummary{}, err
	}
	return domain.ComputeGatewayTelemetrySummary(logs, s.repo.Now()), nil
}

func (s *Service) ListMonitorViews(ctx context.Context, scope domain.Scope) ([]domain.MonitorView, error) {
	return s.repo.ListMonitorViews(ctx, scope)
}

func (s *Service) CreateMonitorView(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name string, layout map[string]any) (domain.MonitorView, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.MonitorView{}, domain.ValidationError("监控视图名称不能为空")
	}
	return s.repo.CreateMonitorView(ctx, scope, name, layout, tc.SubjectID)
}
