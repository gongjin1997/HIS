package httptransport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/httpx"
	"github.com/kinstall/kinstall/pkg/platform/netguard"
)

// handleGatewayProxy implements LiveOps 03.1 streaming reverse proxy:
// lock-free atomic.Pointer route match -> auth & method check -> GCRA atomic rate limit ->
// three-state circuit breaker -> header/query param mapping + anti-spoof HMAC signing ->
// httputil.ReverseProxy streaming forward -> call log & bucket telemetry!
func (s *Server) handleGatewayProxy(w http.ResponseWriter, r *http.Request) {
	tc, _ := ctxScope(r)
	routeKey := chi.URLParam(r, "routeKey")
	rec, ok := s.d.Gateway.MatchRoute(r.Context(), tc.TenantID, routeKey)
	if !ok {
		httpx.WriteError(w, http.StatusNotFound, "GATEWAY_ROUTE_NOT_FOUND", "动态网关未命中有效路由: "+routeKey, nil)
		return
	}
	rt := rec.Route
	rtr := rec.Router
	now := time.Now().UTC()
	traceID := httpx.TraceIDFromContext(r.Context())

	if rt.HTTPMethod != "" && rt.HTTPMethod != "ANY" && !strings.EqualFold(rt.HTTPMethod, r.Method) {
		httpx.WriteError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "路由不允许此 HTTP 方法", nil)
		return
	}
	if len(rt.AllowedAppIDs) > 0 && !slices.Contains(rt.AllowedAppIDs, tc.AppID) && !tc.HasPerm("*") {
		httpx.WriteError(w, http.StatusForbidden, "AUTH_FORBIDDEN", "当前应用未被授权访问此动态网关路由", nil)
		return
	}

	// 1. Atomic GCRA Rate Limiting
	qps := rt.RateLimitQPS
	if qps <= 0 {
		qps = rtr.RateLimitQPS
	}
	burst := rt.RateBurst
	if burst <= 0 {
		burst = rtr.Burst
	}
	gcraKey := rt.TenantID + ":" + rt.RouteKey
	if dec := s.d.Gateway.Limiter().Allow(gcraKey, qps, burst, now); !dec.Allowed {
		retrySec := int(dec.RetryAfter.Seconds()) + 1
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		_ = s.d.Gateway.RecordCallLog(r.Context(), domain.GatewayCallLog{
			TenantID: rt.TenantID, AppID: rt.AppID, RouterID: rtr.RouterID, RouteID: rt.RouteID, RouteKey: rt.RouteKey,
			TraceID: traceID, CallerAppID: tc.AppID, Method: r.Method, RequestPath: r.URL.Path,
			UpstreamCode: http.StatusTooManyRequests, Outcome: "RATE_LIMITED", LatencyMs: 0,
			ErrorMessage: "GCRA rate limit exceeded", OccurredAt: now,
		})
		httpx.WriteError(w, http.StatusTooManyRequests, "SYS_RATE_LIMITED", "请求触发网关 GCRA 限流，请稍后重试", map[string]any{"retryAfterSec": retrySec})
		return
	}

	// 2. Three-State Circuit Breaker
	cbKey := rtr.TenantID + ":" + rtr.RouterID
	openDur := time.Duration(rtr.CBOpenSec) * time.Second
	if openDur <= 0 {
		openDur = 30 * time.Second
	}
	if allowed, cbState := s.d.Gateway.Breakers().Allow(cbKey, rtr.CBMaxFailures, openDur, now); !allowed {
		_ = s.d.Gateway.RecordCallLog(r.Context(), domain.GatewayCallLog{
			TenantID: rt.TenantID, AppID: rt.AppID, RouterID: rtr.RouterID, RouteID: rt.RouteID, RouteKey: rt.RouteKey,
			TraceID: traceID, CallerAppID: tc.AppID, Method: r.Method, RequestPath: r.URL.Path,
			UpstreamCode: http.StatusServiceUnavailable, Outcome: "CIRCUIT_OPEN", LatencyMs: 0,
			ErrorMessage: "circuit breaker " + string(cbState), OccurredAt: now,
		})
		httpx.WriteError(w, http.StatusServiceUnavailable, "SYS_CIRCUIT_OPEN", "上游服务已触发熔断保护，请稍后重试", map[string]any{"circuitState": cbState})
		return
	}

	upURL, err := url.Parse(rt.UpstreamURL)
	if err != nil || (upURL.Scheme != "http" && upURL.Scheme != "https") {
		httpx.WriteError(w, http.StatusBadGateway, "UPSTREAM_INVALID", "网关路由上游地址配置无效", nil)
		return
	}

	// 3. Build Streaming ReverseProxy with Anti-Spoof HMAC Signing & Param Mapping
	t0 := time.Now()
	timeout := time.Duration(rt.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	pctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	var capturedCode int
	var upstreamErr error
	prefixToStrip := "/proxy/" + routeKey
	subPath := strings.TrimPrefix(r.URL.Path, prefixToStrip)
	if !strings.HasPrefix(subPath, "/") && subPath != "" {
		subPath = "/" + subPath
	}

	proxy := &httputil.ReverseProxy{
		Transport: netguard.NewSafeTransport(nil, true),
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upURL)
			targetPath := subPath
			if !rt.StripPrefix && rt.PathPrefix != "" {
				targetPath = strings.TrimRight(rt.PathPrefix, "/") + subPath
			}
			if targetPath == "" {
				targetPath = "/"
			}
			pr.Out.URL.Path = targetPath
			pr.Out.Host = upURL.Host

			// Strip ALL spoofed client internal/gateway/auth headers (LR-02 Fail-Closed)
			for hk := range pr.Out.Header {
				low := strings.ToLower(hk)
				if strings.HasPrefix(low, "x-liveops-") || strings.HasPrefix(low, "x-gateway-") || strings.HasPrefix(low, "x-auth-") {
					pr.Out.Header.Del(hk)
				}
			}
			// Inject verified identity & HMAC gateway signature
			permsCSV := strings.Join(tc.PermList, ",")
			pr.Out.Header.Set("X-LiveOps-Tenant-Id", tc.TenantID)
			pr.Out.Header.Set("X-LiveOps-App-Id", tc.AppID)
			pr.Out.Header.Set("X-LiveOps-User-Id", tc.SubjectID)
			pr.Out.Header.Set("X-LiveOps-Username", tc.Username)
			pr.Out.Header.Set("X-LiveOps-Perms", permsCSV)
			pr.Out.Header.Set("X-Gateway-Timestamp", strconv.FormatInt(now.Unix(), 10))
			if len(s.d.GWSecret) > 0 {
				sig := auth.SignGatewayHeaders(s.d.GWSecret, tc.TenantID, tc.AppID, tc.SubjectID, tc.Username, permsCSV)
				pr.Out.Header.Set("X-LiveOps-Gw-Sig", sig)
				pr.Out.Header.Set("X-Gateway-Signature", sig)
			}
			// Apply static headers & param mappings
			for hk, hv := range rt.StaticHeaders {
				pr.Out.Header.Set(hk, hv)
			}
			applyParamMappings(r, pr.Out, rt.ParamMappings)
		},
		ModifyResponse: func(resp *http.Response) error {
			capturedCode = resp.StatusCode
			resp.Header.Del("Server")
			resp.Header.Del("X-Powered-By")
			resp.Header.Set("X-LiveOps-Route-Key", rt.RouteKey)
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, e error) {
			upstreamErr = e
			capturedCode = http.StatusBadGateway
			httpx.WriteError(rw, http.StatusBadGateway, "UPSTREAM_ERR", "上游网关转发失败: "+e.Error(), nil)
		},
	}

	proxy.ServeHTTP(w, r.WithContext(pctx))
	latMs := time.Since(t0).Milliseconds()

	succeeded := upstreamErr == nil && capturedCode > 0 && capturedCode < 500
	outcome := "OK"
	errText := ""
	if !succeeded {
		outcome = "UPSTREAM_ERR"
		if upstreamErr != nil {
			errText = upstreamErr.Error()
		} else {
			errText = fmt.Sprintf("upstream HTTP %d", capturedCode)
		}
	}
	s.d.Gateway.Breakers().Record(cbKey, rtr.CBMaxFailures, openDur, succeeded, time.Now().UTC())
	_ = s.d.Gateway.RecordCallLog(r.Context(), domain.GatewayCallLog{
		TenantID: rt.TenantID, AppID: rt.AppID, RouterID: rtr.RouterID, RouteID: rt.RouteID, RouteKey: rt.RouteKey,
		TraceID: traceID, CallerAppID: tc.AppID, Method: r.Method, RequestPath: r.URL.Path,
		UpstreamCode: capturedCode, Outcome: outcome, LatencyMs: latMs, ErrorMessage: errText, OccurredAt: now,
	})
}

func applyParamMappings(in, out *http.Request, mappings []domain.ParamMapping) {
	if len(mappings) == 0 {
		return
	}
	q := out.URL.Query()
	for _, m := range mappings {
		var val string
		switch strings.ToLower(m.FromLocation) {
		case "header":
			val = in.Header.Get(m.FromName)
		case "query":
			val = in.URL.Query().Get(m.FromName)
		}
		if val == "" {
			continue
		}
		switch strings.ToLower(m.ToLocation) {
		case "header":
			out.Header.Set(m.ToName, val)
		case "query":
			q.Set(m.ToName, val)
		}
	}
	out.URL.RawQuery = q.Encode()
}

// handleGatewaySandboxTest implements LiveOps 03.1 SSRF-guarded online API sandbox debugging:
// ONLY permits registered routes with sandbox_enabled=true (never raw client-supplied URLs, LR-07).
func (s *Server) handleGatewaySandboxTest(w http.ResponseWriter, r *http.Request) {
	tc, scope := ctxScope(r)
	var req struct {
		RouteID string            `json:"routeId"`
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	}
	if _, err := httpx.DecodeStrictJSON(w, r, &req, 256<<10); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "BAD_REQUEST", err.Error(), nil)
		return
	}
	routes, _, err := s.d.Gateway.ListRoutesDetailed(r.Context(), scope, "")
	if err != nil {
		writeDomainErr(w, err)
		return
	}
	var target *domain.GatewayRoute
	for i := range routes {
		if routes[i].RouteID == req.RouteID || routes[i].RouteKey == req.RouteID {
			target = &routes[i]
			break
		}
	}
	if target == nil {
		httpx.WriteError(w, http.StatusNotFound, "ROUTE_NOT_FOUND", "沙箱仅允许调试已登记的网关路由", nil)
		return
	}
	if !target.SandboxEnabled {
		httpx.WriteError(w, http.StatusForbidden, "SANDBOX_DISABLED", "该路由已禁用在线沙箱调试", nil)
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	sub := strings.TrimSpace(req.Path)
	if sub != "" && !strings.HasPrefix(sub, "/") {
		sub = "/" + sub
	}
	targetURL := strings.TrimRight(target.UpstreamURL, "/") + sub
	// Enforce SSRF validation (always blocks cloud metadata 169.254.0.0/16 & link-local)
	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: netguard.NewSafeTransport(nil, true),
	}
	httpReq, err := http.NewRequestWithContext(r.Context(), method, targetURL, bytes.NewBufferString(req.Body)) // #nosec G704 -- registered route only + netguard anti-SSRF dialer
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "PARAM_INVALID", err.Error(), nil)
		return
	}
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	t0 := time.Now()
	resp, err := client.Do(httpReq) // #nosec G704 -- registered route only + netguard anti-SSRF dialer
	latMs := time.Since(t0).Milliseconds()
	if err != nil {
		code := http.StatusBadGateway
		errCode := "UPSTREAM_ERR"
		if strings.Contains(strings.ToLower(err.Error()), "ssrf blocked") {
			code = http.StatusBadRequest
			errCode = "PARAM_SSRF_BLOCKED"
		}
		_ = s.d.Gateway.RecordCallLog(r.Context(), domain.GatewayCallLog{
			TenantID: scope.TenantID, AppID: scope.AppID, RouterID: target.RouterID, RouteID: target.RouteID, RouteKey: target.RouteKey,
			TraceID: tc.TraceID, CallerAppID: tc.AppID, Method: method, RequestPath: sub,
			UpstreamCode: code, Outcome: "UPSTREAM_ERR", LatencyMs: latMs, ErrorMessage: err.Error(), OccurredAt: time.Now().UTC(),
		})
		httpx.WriteError(w, code, errCode, "沙箱请求失败: "+err.Error(), map[string]any{"latencyMs": latMs})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	respHeaders := make(map[string]string, len(resp.Header))
	for k, vs := range resp.Header {
		respHeaders[k] = strings.Join(vs, ", ")
	}
	outcome := "OK"
	if resp.StatusCode >= 500 {
		outcome = "UPSTREAM_ERR"
	}
	_ = s.d.Gateway.RecordCallLog(r.Context(), domain.GatewayCallLog{
		TenantID: scope.TenantID, AppID: scope.AppID, RouterID: target.RouterID, RouteID: target.RouteID, RouteKey: target.RouteKey,
		TraceID: tc.TraceID, CallerAppID: tc.AppID, Method: method, RequestPath: sub,
		UpstreamCode: resp.StatusCode, Outcome: outcome, LatencyMs: latMs, OccurredAt: time.Now().UTC(),
	})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"routeKey":   target.RouteKey,
		"targetUrl":  targetURL,
		"statusCode": resp.StatusCode,
		"latencyMs":  latMs,
		"headers":    respHeaders,
		"body":       string(rawBody),
	})
}
