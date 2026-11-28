package store

import (
	"context"
	"strings"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/db"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

// ============================================================================
// Config Center Extensions: 5-Env Isolation, Global/Service Parameters & Cross-Env Safe Clone
// ============================================================================

func (r *Repo) ListConfigParameters(ctx context.Context, scope domain.Scope, envTier, level, serviceName string, unmaskSecrets bool) ([]domain.ConfigParameter, error) {
	q := `SELECT tenant_id, app_id, param_id, project_id, env_tier, param_level, service_name, param_key,
	             value_plain, value_cipher, is_secret, description, version, updated_by, created_at, updated_at
	      FROM cfg_parameters WHERE tenant_id=? AND app_id=?`
	args := []any{scope.TenantID, scope.AppID}
	if strings.TrimSpace(envTier) != "" {
		q += ` AND env_tier=?`
		args = append(args, strings.ToLower(strings.TrimSpace(envTier)))
	}
	if strings.TrimSpace(level) != "" {
		q += ` AND param_level=?`
		args = append(args, strings.ToLower(strings.TrimSpace(level)))
	}
	if strings.TrimSpace(serviceName) != "" {
		q += ` AND service_name=?`
		args = append(args, strings.TrimSpace(serviceName))
	}
	q += ` ORDER BY param_level ASC, service_name ASC, param_key ASC`

	rows, err := r.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []domain.ConfigParameter
	for rows.Next() {
		var p domain.ConfigParameter
		var plain, cipher, ca, ua string
		var sec int
		if err := rows.Scan(
			&p.TenantID, &p.AppID, &p.ParamID, &p.ProjectID, &p.EnvTier, &p.ParamLevel, &p.ServiceName, &p.ParamKey,
			&plain, &cipher, &sec, &p.Description, &p.Version, &p.UpdatedBy, &ca, &ua,
		); err != nil {
			return nil, err
		}
		p.IsSecret = sec != 0
		p.Ciphertext = cipher
		if p.IsSecret {
			if unmaskSecrets && r.codec != nil && cipher != "" {
				aad := []byte(p.TenantID + ":" + p.AppID + ":param:" + p.EnvTier + ":" + p.ParamLevel + ":" + p.ServiceName + ":" + p.ParamKey)
				if pt, derr := r.codec.Open(cipher, aad); derr == nil {
					p.Value = string(pt)
				} else {
					p.Value = "***DECRYPT_ERR***"
				}
			} else {
				p.Value = "***MASKED***"
			}
		} else {
			p.Value = plain
		}
		p.CreatedAt, p.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *Repo) UpsertConfigParameter(ctx context.Context, scope domain.Scope, envTier, level, serviceName, key, val, desc string, isSecret bool, actorID string) (domain.ConfigParameter, error) {
	envTier = strings.ToLower(strings.TrimSpace(envTier))
	if envTier == "" {
		envTier = "prod"
	}
	if !domain.IsValidEnvTier(envTier) {
		return domain.ConfigParameter{}, domain.ValidationError("环境标识必须为 dev / sit / uat / beta / prod 之一")
	}
	level = strings.ToLower(strings.TrimSpace(level))
	if level != "global" && level != "service" {
		return domain.ConfigParameter{}, domain.ValidationError("参数层级必须为 global 或 service")
	}
	if level == "global" {
		serviceName = ""
	}
	if level == "service" && strings.TrimSpace(serviceName) == "" {
		return domain.ConfigParameter{}, domain.ValidationError("服务级参数必须指定 service_name")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return domain.ConfigParameter{}, domain.ValidationError("参数键 param_key 不能为空")
	}

	plainVal := val
	cipherVal := ""
	if isSecret {
		plainVal = ""
		if r.codec != nil {
			aad := []byte(scope.TenantID + ":" + scope.AppID + ":param:" + envTier + ":" + level + ":" + serviceName + ":" + key)
			ct, err := r.codec.Seal([]byte(val), aad)
			if err != nil {
				return domain.ConfigParameter{}, err
			}
			cipherVal = ct
		}
	}

	now := r.Now()
	nowStr := formatTime(now)
	var out domain.ConfigParameter
	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		var existingID, ca string
		var ver int64
		err := tx.QueryRow(ctx,
			`SELECT param_id, version, created_at FROM cfg_parameters
			 WHERE tenant_id=? AND app_id=? AND env_tier=? AND param_level=? AND service_name=? AND param_key=?`,
			scope.TenantID, scope.AppID, envTier, level, serviceName, key,
		).Scan(&existingID, &ver, &ca)
		if err == nil {
			ver++
			if _, uerr := tx.Exec(ctx,
				`UPDATE cfg_parameters SET value_plain=?, value_cipher=?, is_secret=?, description=?, version=?, updated_by=?, updated_at=?
				 WHERE tenant_id=? AND app_id=? AND param_id=?`,
				plainVal, cipherVal, boolInt(isSecret), desc, ver, actorID, nowStr, scope.TenantID, scope.AppID, existingID,
			); uerr != nil {
				return uerr
			}
			out = domain.ConfigParameter{
				TenantID: scope.TenantID, AppID: scope.AppID, ParamID: existingID, ProjectID: scope.ProjectID,
				EnvTier: envTier, ParamLevel: level, ServiceName: serviceName, ParamKey: key,
				Value: displayParamValue(val, isSecret), IsSecret: isSecret, Description: desc,
				Version: ver, UpdatedBy: actorID, CreatedAt: parseTime(ca), UpdatedAt: now,
			}
			return nil
		}
		pid := id.New("prm")
		if _, ierr := tx.Exec(ctx,
			`INSERT INTO cfg_parameters (tenant_id, app_id, param_id, project_id, env_tier, param_level, service_name, param_key,
			 value_plain, value_cipher, is_secret, description, version, updated_by, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
			scope.TenantID, scope.AppID, pid, scope.ProjectID, envTier, level, serviceName, key,
			plainVal, cipherVal, boolInt(isSecret), desc, actorID, nowStr, nowStr,
		); ierr != nil {
			return ierr
		}
		out = domain.ConfigParameter{
			TenantID: scope.TenantID, AppID: scope.AppID, ParamID: pid, ProjectID: scope.ProjectID,
			EnvTier: envTier, ParamLevel: level, ServiceName: serviceName, ParamKey: key,
			Value: displayParamValue(val, isSecret), IsSecret: isSecret, Description: desc,
			Version: 1, UpdatedBy: actorID, CreatedAt: now, UpdatedAt: now,
		}
		return nil
	})
	return out, err
}

func displayParamValue(val string, isSecret bool) string {
	if isSecret {
		return "***MASKED***"
	}
	return val
}

func (r *Repo) DeleteConfigParameter(ctx context.Context, scope domain.Scope, paramID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM cfg_parameters WHERE tenant_id=? AND app_id=? AND param_id=?`, scope.TenantID, scope.AppID, paramID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("参数不存在")
	}
	return nil
}

func (r *Repo) UpdateConfigurationMetadata(ctx context.Context, scope domain.Scope, cfgID, envTier, etag string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE cfg_configurations SET env_tier=?, etag=? WHERE tenant_id=? AND app_id=? AND cfg_id=?`,
		envTier, etag, scope.TenantID, scope.AppID, cfgID,
	)
	return err
}

func (r *Repo) GetConfigurationEnvAndETag(ctx context.Context, scope domain.Scope, cfgID string) (string, string, error) {
	var envTier, etag string
	err := r.db.QueryRow(ctx,
		`SELECT env_tier, etag FROM cfg_configurations WHERE tenant_id=? AND app_id=? AND cfg_id=? AND deleted=0`,
		scope.TenantID, scope.AppID, cfgID,
	).Scan(&envTier, &etag)
	if err != nil {
		return "", "", mapNotFound(err, "配置不存在")
	}
	return envTier, etag, nil
}
