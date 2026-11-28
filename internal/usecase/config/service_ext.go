package config

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
)

// WatchBroker wakes long-polling config watch subscribers immediately upon configuration updates (LiveOps 03.4).
type WatchBroker struct {
	mu   sync.RWMutex
	subs map[string]map[chan string]struct{}
}

var defaultWatchBroker = &WatchBroker{subs: make(map[string]map[chan string]struct{})}

func (b *WatchBroker) Subscribe(key string) (<-chan string, func()) {
	ch := make(chan string, 4)
	b.mu.Lock()
	if b.subs[key] == nil {
		b.subs[key] = make(map[chan string]struct{})
	}
	b.subs[key][ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if m, ok := b.subs[key]; ok {
			delete(m, ch)
			if len(m) == 0 {
				delete(b.subs, key)
			}
		}
		b.mu.Unlock()
	}
}

func (b *WatchBroker) Notify(key, etag string) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subs[key] {
		select {
		case ch <- etag:
		default:
		}
	}
}

// PublishWatchEvent notifies subscribers waiting on a configuration's ETag change.
func (s *Service) PublishWatchEvent(scope domain.Scope, cfgID, etag string) {
	defaultWatchBroker.Notify(scope.TenantID+":"+scope.AppID+":"+cfgID, etag)
}

// WatchConfiguration supports conditional If-None-Match (304) and long-polling up to 55s (LiveOps 03.4).
func (s *Service) WatchConfiguration(ctx context.Context, scope domain.Scope, cfgID, ifNoneMatch string, timeout time.Duration) (domain.Configuration, string, bool, error) {
	c, err := s.repo.GetConfiguration(ctx, scope, cfgID)
	if err != nil {
		return domain.Configuration{}, "", false, err
	}
	etag := domain.ComputeCanonicalETag(c.Entries)
	envTier, _, _ := s.repo.GetConfigurationEnvAndETag(ctx, scope, cfgID)
	if envTier != "" {
		c.EnvTier = envTier
	}
	c.ETag = etag
	cleanMatch := strings.Trim(strings.TrimSpace(ifNoneMatch), "\"")
	if cleanMatch == "" || cleanMatch != etag {
		return maskConfig(c), etag, true, nil
	}
	if timeout <= 0 {
		return domain.Configuration{}, etag, false, nil
	}
	if timeout > 55*time.Second {
		timeout = 55 * time.Second
	}
	ch, unsub := defaultWatchBroker.Subscribe(scope.TenantID + ":" + scope.AppID + ":" + cfgID)
	defer unsub()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return domain.Configuration{}, etag, false, ctx.Err()
	case <-timer.C:
		return domain.Configuration{}, etag, false, nil
	case <-ch:
		c2, err := s.repo.GetConfiguration(ctx, scope, cfgID)
		if err != nil {
			return domain.Configuration{}, etag, false, err
		}
		etag2 := domain.ComputeCanonicalETag(c2.Entries)
		c2.ETag = etag2
		return maskConfig(c2), etag2, true, nil
	}
}

// CloneConfiguration safely clones a configuration to another environment tier, automatically blanking secret entries when targeting prod (LiveOps 03.4).
func (s *Service) CloneConfiguration(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, sourceCfgID, targetName, targetEnvTier string) (domain.Configuration, error) {
	targetEnvTier = strings.ToLower(strings.TrimSpace(targetEnvTier))
	if !domain.IsValidEnvTier(targetEnvTier) {
		return domain.Configuration{}, domain.ValidationError("目标环境必须为 dev / sit / uat / beta / prod 之一")
	}
	src, err := s.repo.GetConfiguration(ctx, scope, sourceCfgID)
	if err != nil {
		return domain.Configuration{}, err
	}
	targetName = strings.TrimSpace(targetName)
	if targetName == "" {
		targetName = src.Name + "-" + targetEnvTier
	}
	entries := make([]domain.ConfigEntry, 0, len(src.Entries))
	for _, e := range src.Entries {
		cp := e
		if cp.IsSecret {
			// LiveOps 03.4 security rule: never copy test/non-prod secret material into another environment!
			cp.Value = "__PENDING_SECRET_INJECTION__"
			cp.Ciphertext = ""
			cp.Comment = strings.TrimSpace(cp.Comment + " [跨环境克隆占位，请重新注入目标环境密钥]")
		}
		entries = append(entries, cp)
	}
	created, err := s.CreateConfiguration(ctx, tc, scope, src.ProjectID, targetName, src.Format, src.Description+" (克隆自 "+src.Name+")", entries)
	if err != nil {
		return domain.Configuration{}, err
	}
	etag := domain.ComputeCanonicalETag(created.Entries)
	_ = s.repo.UpdateConfigurationMetadata(ctx, scope, created.CfgID, targetEnvTier, etag)
	created.EnvTier = targetEnvTier
	created.ETag = etag
	return created, nil
}

// RollbackConfiguration creates a new immutable monotonically increasing version from a historical snapshot (LiveOps 03.4).
func (s *Service) RollbackConfiguration(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, cfgID string, targetVersion, expectedVer int64) (domain.Configuration, error) {
	snaps, err := s.repo.ListConfigHistory(ctx, scope, cfgID)
	if err != nil {
		return domain.Configuration{}, err
	}
	var target *domain.ConfigSnapshot
	for i := range snaps {
		if snaps[i].Version == targetVersion {
			target = &snaps[i]
			break
		}
	}
	if target == nil {
		return domain.Configuration{}, domain.NotFoundError(fmt.Sprintf("历史版本 v%d 不存在", targetVersion))
	}
	cur, err := s.repo.GetConfiguration(ctx, scope, cfgID)
	if err != nil {
		return domain.Configuration{}, err
	}
	summary := fmt.Sprintf("回滚至历史不可变快照 v%d", targetVersion)
	updated, err := s.repo.UpdateConfiguration(ctx, scope, cfgID, expectedVer, cur.Description, summary, tc.SubjectID, target.Entries)
	if err != nil {
		return domain.Configuration{}, err
	}
	etag := domain.ComputeCanonicalETag(updated.Entries)
	envTier, _, _ := s.repo.GetConfigurationEnvAndETag(ctx, scope, cfgID)
	if envTier == "" {
		envTier = "prod"
	}
	_ = s.repo.UpdateConfigurationMetadata(ctx, scope, cfgID, envTier, etag)
	s.PublishWatchEvent(scope, cfgID, etag)
	_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
		TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
		Action: "CONFIG_ROLLBACK", ResourceType: "configuration", ResourceID: cfgID, RequestID: tc.TraceID,
	}, "config", 200, fmt.Sprintf("回滚配置 %s 至 v%d（生成新版本 v%d）", cur.Name, targetVersion, updated.Version))
	updated.EnvTier = envTier
	updated.ETag = etag
	return maskConfig(updated), nil
}

func (s *Service) SetEnvTierAndValidate(ctx context.Context, scope domain.Scope, cfgID, envTier string) error {
	envTier = strings.ToLower(strings.TrimSpace(envTier))
	if envTier == "" {
		envTier = "prod"
	}
	if !domain.IsValidEnvTier(envTier) {
		return domain.ValidationError("无效的环境标识，仅允许 dev/sit/uat/beta/prod")
	}
	c, err := s.repo.GetConfiguration(ctx, scope, cfgID)
	if err != nil {
		return err
	}
	etag := domain.ComputeCanonicalETag(c.Entries)
	if err := s.repo.UpdateConfigurationMetadata(ctx, scope, cfgID, envTier, etag); err != nil {
		return err
	}
	s.PublishWatchEvent(scope, cfgID, etag)
	return nil
}

// Global & Service Parameters CRUD (feeding 3-level merge in Domain 5)
func (s *Service) ListParameters(ctx context.Context, scope domain.Scope, envTier, level, serviceName string) ([]domain.ConfigParameter, error) {
	return s.repo.ListConfigParameters(ctx, scope, envTier, level, serviceName, false)
}

func (s *Service) UpsertParameter(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, envTier, level, serviceName, key, val, desc string, isSecret bool) (domain.ConfigParameter, error) {
	p, err := s.repo.UpsertConfigParameter(ctx, scope, envTier, level, serviceName, key, val, desc, isSecret, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "CONFIG_PARAM_UPSERT", ResourceType: "config_parameter", ResourceID: p.ParamID, RequestID: tc.TraceID,
		}, "config", 200, fmt.Sprintf("维护 %s/%s 参数 %s", p.EnvTier, p.ParamLevel, p.ParamKey))
	}
	return p, err
}

func (s *Service) DeleteParameter(ctx context.Context, scope domain.Scope, paramID string) error {
	return s.repo.DeleteConfigParameter(ctx, scope, paramID)
}
