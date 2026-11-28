package domain

import (
	"slices"
	"time"
)

type ParamMapping struct {
	FromLocation string `json:"from_location"` // header | query | path
	FromName     string `json:"from_name"`
	ToLocation   string `json:"to_location"` // header | query
	ToName       string `json:"to_name"`
	Required     bool   `json:"required"`
}

type GatewayRouter struct {
	TenantID      string    `json:"tenant_id"`
	AppID         string    `json:"app_id"`
	RouterID      string    `json:"router_id"`
	Name          string    `json:"name"`
	ListenHost    string    `json:"listen_host"`
	UpstreamURL   string    `json:"upstream_url"`
	RateLimitQPS  int       `json:"rate_limit_qps"`
	Burst         int       `json:"burst"`
	CBMaxFailures int       `json:"cb_max_failures"`
	CBOpenSec     int       `json:"cb_open_sec"`
	CircuitState  string    `json:"circuit_state,omitempty"`
	Status        string    `json:"status"`
	RouteVersion  int64     `json:"route_version,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type GatewayRoute struct {
	TenantID       string            `json:"tenant_id"`
	AppID          string            `json:"app_id"`
	RouteID        string            `json:"route_id"`
	RouterID       string            `json:"router_id"`
	RouteKey       string            `json:"route_key"`
	Name           string            `json:"name"`
	HTTPMethod     string            `json:"http_method"` // ANY | GET | POST | PUT | DELETE | PATCH
	PathPrefix     string            `json:"path_prefix"`
	UpstreamURL    string            `json:"upstream_url"`
	AuthMode       string            `json:"auth_mode"` // OIDC_OR_APPKEY | APPKEY_ONLY | MTLS_ONLY
	AllowedAppIDs  []string          `json:"allowed_app_ids"`
	IsDefault      bool              `json:"is_default"`
	StripPrefix    bool              `json:"strip_prefix"`
	TimeoutMs      int               `json:"timeout_ms"`
	RateLimitQPS   int               `json:"rate_limit_qps"`
	RateBurst      int               `json:"rate_burst"`
	ParamMappings  []ParamMapping    `json:"param_mappings"`
	StaticHeaders  map[string]string `json:"static_headers"`
	SandboxEnabled bool              `json:"sandbox_enabled"`
	Enabled        bool              `json:"enabled"`
	Status         string            `json:"status"`
	Version        int64             `json:"version"`
	RouteVersion   int64             `json:"route_version,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

type GatewayCallLog struct {
	TenantID     string    `json:"tenant_id"`
	AppID        string    `json:"app_id"`
	LogID        string    `json:"log_id"`
	RouterID     string    `json:"router_id"`
	RouteID      string    `json:"route_id"`
	RouteKey     string    `json:"route_key"`
	TraceID      string    `json:"trace_id"`
	CallerAppID  string    `json:"caller_app_id"`
	Method       string    `json:"method"`
	RequestPath  string    `json:"request_path"`
	UpstreamCode int       `json:"upstream_code"`
	Outcome      string    `json:"outcome"` // OK | RATE_LIMITED | CIRCUIT_OPEN | UPSTREAM_ERR
	LatencyMs    int64     `json:"latency_ms"`
	ErrorMessage string    `json:"error_message,omitempty"`
	OccurredAt   time.Time `json:"occurred_at"`
}

type MonitorView struct {
	TenantID  string         `json:"tenant_id"`
	AppID     string         `json:"app_id"`
	ViewID    string         `json:"view_id"`
	ViewName  string         `json:"view_name"`
	Layout    map[string]any `json:"layout"`
	CreatedBy string         `json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type TelemetryBucket struct {
	TenantID       string    `json:"tenant_id"`
	AppID          string    `json:"app_id"`
	RouterID       string    `json:"router_id"`
	BucketKind     string    `json:"bucket_kind"` // day | month
	BucketKey      string    `json:"bucket_key"`
	TotalRequests  int64     `json:"total_requests"`
	ErrorRequests  int64     `json:"error_requests"`
	TotalLatencyMs int64     `json:"total_latency_ms"`
	AvgLatencyMs   float64   `json:"avg_latency_ms"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type GatewayMetricsPoint struct {
	Key          string  `json:"key"`
	Total        int64   `json:"total"`
	Succeeded    int64   `json:"succeeded"`
	Failed       int64   `json:"failed"`
	RateLimited  int64   `json:"rate_limited"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
}

type GatewayTelemetrySummary struct {
	HistoryCount        int64                 `json:"history_count"`
	HistorySuccessCount int64                 `json:"history_success_count"`
	TodayCount          int64                 `json:"today_count"`
	TodaySuccessCount   int64                 `json:"today_success_count"`
	RateLimitedCount    int64                 `json:"rate_limited_count"`
	CircuitOpenCount    int64                 `json:"circuit_open_count"`
	P50LatencyMs        int64                 `json:"p50_latency_ms"`
	P95LatencyMs        int64                 `json:"p95_latency_ms"`
	SevenDaySeries      []GatewayMetricsPoint `json:"seven_day_series"`
	TwelveMonthSeries   []GatewayMetricsPoint `json:"twelve_month_series"`
}

// ComputeGatewayTelemetrySummary computes exact 7-day, 12-month, success rates, and P50/P95 latencies from call logs.
func ComputeGatewayTelemetrySummary(logs []GatewayCallLog, now time.Time) GatewayTelemetrySummary {
	nowUTC := now.UTC()
	todayKey := nowUTC.Format("20060102")
	dayMap := make(map[string]*GatewayMetricsPoint, 7)
	dayOrder := make([]string, 0, 7)
	for i := 6; i >= 0; i-- {
		k := nowUTC.AddDate(0, 0, -i).Format("20060102")
		dayOrder = append(dayOrder, k)
		dayMap[k] = &GatewayMetricsPoint{Key: k}
	}
	monthMap := make(map[string]*GatewayMetricsPoint, 12)
	monthOrder := make([]string, 0, 12)
	baseMonth := time.Date(nowUTC.Year(), nowUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	for i := 11; i >= 0; i-- {
		k := baseMonth.AddDate(0, -i, 0).Format("200601")
		monthOrder = append(monthOrder, k)
		monthMap[k] = &GatewayMetricsPoint{Key: k}
	}

	var sum GatewayTelemetrySummary
	latencies := make([]int64, 0, len(logs))
	dayLatSum := make(map[string]int64)
	monthLatSum := make(map[string]int64)

	for _, l := range logs {
		sum.HistoryCount++
		isOK := l.Outcome == "OK"
		if isOK {
			sum.HistorySuccessCount++
		}
		if l.Outcome == "RATE_LIMITED" {
			sum.RateLimitedCount++
		}
		if l.Outcome == "CIRCUIT_OPEN" {
			sum.CircuitOpenCount++
		}
		latencies = append(latencies, l.LatencyMs)

		tUTC := l.OccurredAt.UTC()
		dk := tUTC.Format("20060102")
		if dk == todayKey {
			sum.TodayCount++
			if isOK {
				sum.TodaySuccessCount++
			}
		}
		if pt, ok := dayMap[dk]; ok {
			pt.Total++
			if isOK {
				pt.Succeeded++
			} else {
				pt.Failed++
			}
			if l.Outcome == "RATE_LIMITED" {
				pt.RateLimited++
			}
			dayLatSum[dk] += l.LatencyMs
		}
		mk := tUTC.Format("200601")
		if pt, ok := monthMap[mk]; ok {
			pt.Total++
			if isOK {
				pt.Succeeded++
			} else {
				pt.Failed++
			}
			if l.Outcome == "RATE_LIMITED" {
				pt.RateLimited++
			}
			monthLatSum[mk] += l.LatencyMs
		}
	}

	if len(latencies) > 0 {
		slices.Sort(latencies)
		sum.P50LatencyMs = latencies[(len(latencies)-1)*50/100]
		sum.P95LatencyMs = latencies[(len(latencies)-1)*95/100]
	}
	for _, k := range dayOrder {
		pt := dayMap[k]
		if pt.Total > 0 {
			pt.AvgLatencyMs = float64(dayLatSum[k]) / float64(pt.Total)
		}
		sum.SevenDaySeries = append(sum.SevenDaySeries, *pt)
	}
	for _, k := range monthOrder {
		pt := monthMap[k]
		if pt.Total > 0 {
			pt.AvgLatencyMs = float64(monthLatSum[k]) / float64(pt.Total)
		}
		sum.TwelveMonthSeries = append(sum.TwelveMonthSeries, *pt)
	}
	return sum
}

type ArtifactFile struct {
	TenantID           string     `json:"tenant_id"`
	AppID              string     `json:"app_id"`
	FileID             string     `json:"file_id"`
	Filename           string     `json:"filename"`
	ContentType        string     `json:"content_type"`
	SizeBytes          int64      `json:"size_bytes"`
	SHA256             string     `json:"sha256"`
	StoragePath        string     `json:"storage_path"`
	Ed25519Sig         string     `json:"ed25519_sig,omitempty"`
	CMSVerified        bool       `json:"cms_verified"`
	DedupSavedBytes    int64      `json:"dedup_saved_bytes"`
	VerificationStatus string     `json:"verification_status"` // PENDING | VERIFIED | REJECTED
	VerifiedAt         *time.Time `json:"verified_at,omitempty"`
	CreatedBy          string     `json:"created_by"`
	CreatedAt          time.Time  `json:"created_at"`
}

type ArtifactRelease struct {
	TenantID   string     `json:"tenant_id"`
	AppID      string     `json:"app_id"`
	ReleaseID  string     `json:"release_id"`
	Name       string     `json:"name"`
	Version    string     `json:"version"`
	FileID     string     `json:"file_id"`
	Status     string     `json:"status"` // DRAFT | PROMOTED | ARCHIVED
	Notes      string     `json:"notes"`
	PromotedAt *time.Time `json:"promoted_at,omitempty"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
}

type ArtifactAttachment struct {
	TenantID     string    `json:"tenant_id"`
	AppID        string    `json:"app_id"`
	AttachmentID string    `json:"attachment_id"`
	OwnerType    string    `json:"owner_type"`
	OwnerID      string    `json:"owner_id"`
	FileID       string    `json:"file_id"`
	CreatedAt    time.Time `json:"created_at"`
}
