package store

import (
	"context"
	"strings"
	"time"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/crypto"
	"github.com/kinstall/kinstall/pkg/platform/db"
	"github.com/kinstall/kinstall/pkg/platform/id"
)

// ============================================================================
// Domain 7 Repository: BasicOM Ops Scripts & Jobs, SoftStore Ed25519/CAS & Native OCI Push
// ============================================================================

func (r *Repo) ListOpsScripts(ctx context.Context, scope domain.Scope) ([]domain.OpsScript, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, script_id, project_id, script_name, interpreter, content, sha256, ed25519_sig, params_schema, description, version, created_by, created_at, updated_at
		 FROM foundation_ops_scripts WHERE tenant_id=? AND app_id=? ORDER BY updated_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.OpsScript
	for rows.Next() {
		var s domain.OpsScript
		var praw, ca, ua string
		if err := rows.Scan(&s.TenantID, &s.AppID, &s.ScriptID, &s.ProjectID, &s.ScriptName, &s.Interpreter, &s.Content, &s.SHA256, &s.Ed25519Sig, &praw, &s.Description, &s.Version, &s.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		unmarshalJSON(praw, &s.ParamsSchema)
		s.CreatedAt, s.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *Repo) GetOpsScript(ctx context.Context, scope domain.Scope, scriptID string) (domain.OpsScript, error) {
	var s domain.OpsScript
	var praw, ca, ua string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, script_id, project_id, script_name, interpreter, content, sha256, ed25519_sig, params_schema, description, version, created_by, created_at, updated_at
		 FROM foundation_ops_scripts WHERE tenant_id=? AND app_id=? AND script_id=?`,
		scope.TenantID, scope.AppID, scriptID,
	).Scan(&s.TenantID, &s.AppID, &s.ScriptID, &s.ProjectID, &s.ScriptName, &s.Interpreter, &s.Content, &s.SHA256, &s.Ed25519Sig, &praw, &s.Description, &s.Version, &s.CreatedBy, &ca, &ua)
	if err != nil {
		return domain.OpsScript{}, mapNotFound(err, "运维脚本不存在")
	}
	unmarshalJSON(praw, &s.ParamsSchema)
	s.CreatedAt, s.UpdatedAt = parseTime(ca), parseTime(ua)
	return s, nil
}

func (r *Repo) CreateOpsScript(ctx context.Context, scope domain.Scope, name, interpreter, content, desc string, paramsSchema []map[string]any, actorID string) (domain.OpsScript, error) {
	if err := domain.CheckScriptRiskPolicy(interpreter, content); err != nil {
		return domain.OpsScript{}, err
	}
	digest := crypto.SHA256Hex([]byte(content))
	sig := ""
	if r.codec != nil {
		sig = r.codec.SignBytes([]byte(digest))
	}
	now := r.Now()
	nowStr := formatTime(now)
	sid := id.New("scr")
	s := domain.OpsScript{
		TenantID: scope.TenantID, AppID: scope.AppID, ScriptID: sid, ProjectID: scope.ProjectID,
		ScriptName: name, Interpreter: strings.ToLower(interpreter), Content: content,
		SHA256: digest, Ed25519Sig: sig, ParamsSchema: paramsSchema, Description: desc,
		Version: 1, CreatedBy: actorID, CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO foundation_ops_scripts (tenant_id, app_id, script_id, project_id, script_name, interpreter, content, sha256, ed25519_sig, params_schema, description, version, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		s.TenantID, s.AppID, s.ScriptID, s.ProjectID, s.ScriptName, s.Interpreter, s.Content, s.SHA256, s.Ed25519Sig,
		marshalJSON(s.ParamsSchema), s.Description, actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.OpsScript{}, domain.NewError(domain.ErrAlreadyExists, "SCRIPT_EXISTS", "同名运维脚本已存在", nil)
	}
	return s, err
}

func (r *Repo) DeleteOpsScript(ctx context.Context, scope domain.Scope, scriptID string) error {
	res, err := r.db.Exec(ctx, `DELETE FROM foundation_ops_scripts WHERE tenant_id=? AND app_id=? AND script_id=?`, scope.TenantID, scope.AppID, scriptID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.NotFoundError("运维脚本不存在")
	}
	return nil
}

func (r *Repo) CreateBasicOMJob(ctx context.Context, scope domain.Scope, job domain.BasicOMJob, targets []domain.BasicOMTarget) (domain.BasicOMJob, error) {
	now := r.Now()
	nowStr := formatTime(now)
	if job.JobID == "" {
		job.JobID = id.New("bom")
	}
	job.TenantID, job.AppID = scope.TenantID, scope.AppID
	if job.ProjectID == "" {
		job.ProjectID = scope.ProjectID
	}
	job.Status = "RUNNING"
	job.TotalTargets = len(targets)
	job.StartedAt = &now
	job.CreatedAt, job.UpdatedAt = now, now
	if job.Payload == nil {
		job.Payload = map[string]any{}
	}

	err := r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO foundation_basicom_jobs (tenant_id, app_id, job_id, project_id, job_name, job_kind, script_id, artifact_id, payload_json, orc_ticket_no, status, total_targets, succeeded_cnt, failed_cnt, created_by, started_at, finished_at, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'RUNNING', ?, 0, 0, ?, ?, '', ?, ?)`,
			job.TenantID, job.AppID, job.JobID, job.ProjectID, job.JobName, job.JobKind, job.ScriptID, job.ArtifactID,
			marshalJSON(job.Payload), job.ORCTicketNo, len(targets), job.CreatedBy, nowStr, nowStr, nowStr,
		); err != nil {
			return err
		}
		for i := range targets {
			t := &targets[i]
			t.TenantID, t.AppID, t.JobID = job.TenantID, job.AppID, job.JobID
			if t.TargetID == "" {
				t.TargetID = id.New("btgt")
			}
			if t.Status == "" {
				t.Status = "PENDING"
			}
			t.UpdatedAt = now
			if _, err := tx.Exec(ctx,
				`INSERT INTO foundation_basicom_targets (tenant_id, app_id, job_id, target_id, node_id, hostname, exec_task_id, status, exit_code, output_text, duration_ms, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				t.TenantID, t.AppID, t.JobID, t.TargetID, t.NodeID, t.Hostname, t.ExecTaskID, t.Status, t.ExitCode, t.OutputText, t.DurationMs, nowStr,
			); err != nil {
				return err
			}
		}
		return nil
	})
	job.Targets = targets
	return job, err
}

func (r *Repo) SyncBasicOMTarget(ctx context.Context, scope domain.Scope, jobID, execTaskID, status string, exitCode int, outputText string, durationMs int64) error {
	nowStr := r.NowStr()
	return r.db.WithScopeTx(ctx, dbScope(scope), func(ctx context.Context, tx *db.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE foundation_basicom_targets SET status=?, exit_code=?, output_text=?, duration_ms=?, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND job_id=? AND exec_task_id=?`,
			status, exitCode, outputText, durationMs, nowStr, scope.TenantID, scope.AppID, jobID, execTaskID,
		); err != nil {
			return err
		}
		var total, succ, fail, active int
		if err := func() error {
			rows, err := tx.Query(ctx, `SELECT status FROM foundation_basicom_targets WHERE tenant_id=? AND app_id=? AND job_id=?`, scope.TenantID, scope.AppID, jobID)
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var st string
				if err := rows.Scan(&st); err == nil {
					total++
					switch st {
					case "SUCCEEDED":
						succ++
					case "FAILED", "TIMED_OUT", "CANCELLED":
						fail++
					default:
						active++
					}
				}
			}
			return rows.Err()
		}(); err != nil {
			return err
		}
		jobStatus := "RUNNING"
		finStr := ""
		if active == 0 && total > 0 {
			finStr = nowStr
			switch {
			case fail == 0:
				jobStatus = "SUCCEEDED"
			case succ == 0:
				jobStatus = "FAILED"
			default:
				jobStatus = "PARTIAL"
			}
		}
		_, err := tx.Exec(ctx,
			`UPDATE foundation_basicom_jobs SET status=?, succeeded_cnt=?, failed_cnt=?, finished_at=CASE WHEN ?<>'' THEN ? ELSE finished_at END, updated_at=?
			 WHERE tenant_id=? AND app_id=? AND job_id=?`,
			jobStatus, succ, fail, finStr, finStr, nowStr, scope.TenantID, scope.AppID, jobID,
		)
		return err
	})
}

func (r *Repo) ListBasicOMJobs(ctx context.Context, scope domain.Scope, limit int) ([]domain.BasicOMJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, job_id, project_id, job_name, job_kind, script_id, artifact_id, payload_json, orc_ticket_no, status, total_targets, succeeded_cnt, failed_cnt, created_by, started_at, finished_at, created_at, updated_at
		 FROM foundation_basicom_jobs WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC LIMIT ?`,
		scope.TenantID, scope.AppID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.BasicOMJob
	for rows.Next() {
		var j domain.BasicOMJob
		var praw, sa, fa, ca, ua string
		if err := rows.Scan(&j.TenantID, &j.AppID, &j.JobID, &j.ProjectID, &j.JobName, &j.JobKind, &j.ScriptID, &j.ArtifactID, &praw, &j.ORCTicketNo, &j.Status, &j.TotalTargets, &j.SucceededCnt, &j.FailedCnt, &j.CreatedBy, &sa, &fa, &ca, &ua); err != nil {
			return nil, err
		}
		j.Payload = make(map[string]any)
		unmarshalJSON(praw, &j.Payload)
		j.StartedAt, j.FinishedAt = parseTimePtr(sa), parseTimePtr(fa)
		j.CreatedAt, j.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Targets, _ = r.ListBasicOMTargets(ctx, scope, out[i].JobID)
	}
	return out, nil
}

func (r *Repo) GetBasicOMJob(ctx context.Context, scope domain.Scope, jobID string) (domain.BasicOMJob, error) {
	var j domain.BasicOMJob
	var praw, sa, fa, ca, ua string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, job_id, project_id, job_name, job_kind, script_id, artifact_id, payload_json, orc_ticket_no, status, total_targets, succeeded_cnt, failed_cnt, created_by, started_at, finished_at, created_at, updated_at
		 FROM foundation_basicom_jobs WHERE tenant_id=? AND app_id=? AND job_id=?`,
		scope.TenantID, scope.AppID, jobID,
	).Scan(&j.TenantID, &j.AppID, &j.JobID, &j.ProjectID, &j.JobName, &j.JobKind, &j.ScriptID, &j.ArtifactID, &praw, &j.ORCTicketNo, &j.Status, &j.TotalTargets, &j.SucceededCnt, &j.FailedCnt, &j.CreatedBy, &sa, &fa, &ca, &ua)
	if err != nil {
		return domain.BasicOMJob{}, mapNotFound(err, "基础运维作业不存在")
	}
	j.Payload = make(map[string]any)
	unmarshalJSON(praw, &j.Payload)
	j.StartedAt, j.FinishedAt = parseTimePtr(sa), parseTimePtr(fa)
	j.CreatedAt, j.UpdatedAt = parseTime(ca), parseTime(ua)
	j.Targets, err = r.ListBasicOMTargets(ctx, scope, jobID)
	return j, err
}

func (r *Repo) ListBasicOMTargets(ctx context.Context, scope domain.Scope, jobID string) ([]domain.BasicOMTarget, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, job_id, target_id, node_id, hostname, exec_task_id, status, exit_code, output_text, duration_ms, updated_at
		 FROM foundation_basicom_targets WHERE tenant_id=? AND app_id=? AND job_id=? ORDER BY target_id ASC`,
		scope.TenantID, scope.AppID, jobID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.BasicOMTarget
	for rows.Next() {
		var t domain.BasicOMTarget
		var ua string
		if err := rows.Scan(&t.TenantID, &t.AppID, &t.JobID, &t.TargetID, &t.NodeID, &t.Hostname, &t.ExecTaskID, &t.Status, &t.ExitCode, &t.OutputText, &t.DurationMs, &ua); err != nil {
			return nil, err
		}
		t.UpdatedAt = parseTime(ua)
		out = append(out, t)
	}
	return out, rows.Err()
}

// SoftStore CAS Extended Methods
func (r *Repo) CreateArtifactFileWithSig(ctx context.Context, scope domain.Scope, filename, contentType, sha256Hex, storagePath, ed25519Sig, actorID string, sizeBytes, dedupSaved int64, verified bool) (domain.ArtifactFile, error) {
	now := r.Now()
	nowStr := formatTime(now)
	fid := id.New("file")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	vStatus := "PENDING"
	vAt := ""
	var vPtr *time.Time
	if verified {
		vStatus = "VERIFIED"
		vAt = nowStr
		vPtr = &now
	}
	f := domain.ArtifactFile{
		TenantID: scope.TenantID, AppID: scope.AppID, FileID: fid, Filename: filename,
		ContentType: contentType, SizeBytes: sizeBytes, SHA256: sha256Hex, StoragePath: storagePath,
		Ed25519Sig: ed25519Sig, CMSVerified: verified, DedupSavedBytes: dedupSaved,
		VerificationStatus: vStatus, VerifiedAt: vPtr, CreatedBy: actorID, CreatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO artifact_files (tenant_id, app_id, file_id, filename, content_type, size_bytes, sha256, storage_path, ed25519_sig, cms_verified, dedup_saved_bytes, verification_status, verified_at, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		scope.TenantID, scope.AppID, fid, filename, contentType, sizeBytes, sha256Hex, storagePath, ed25519Sig, boolInt(verified), dedupSaved, vStatus, vAt, actorID, nowStr,
	)
	return f, err
}

func (r *Repo) GetArtifactFile(ctx context.Context, scope domain.Scope, fileID string) (domain.ArtifactFile, error) {
	var f domain.ArtifactFile
	var cms int
	var va, ca string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, file_id, filename, content_type, size_bytes, sha256, storage_path, ed25519_sig, cms_verified, dedup_saved_bytes, verification_status, verified_at, created_by, created_at
		 FROM artifact_files WHERE tenant_id=? AND app_id=? AND file_id=?`,
		scope.TenantID, scope.AppID, fileID,
	).Scan(&f.TenantID, &f.AppID, &f.FileID, &f.Filename, &f.ContentType, &f.SizeBytes, &f.SHA256, &f.StoragePath, &f.Ed25519Sig, &cms, &f.DedupSavedBytes, &f.VerificationStatus, &va, &f.CreatedBy, &ca)
	if err != nil {
		return domain.ArtifactFile{}, mapNotFound(err, "制品文件不存在")
	}
	f.CMSVerified = cms != 0
	f.VerifiedAt, f.CreatedAt = parseTimePtr(va), parseTime(ca)
	return f, nil
}

func (r *Repo) ListArtifactFilesDetailed(ctx context.Context, scope domain.Scope) ([]domain.ArtifactFile, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, file_id, filename, content_type, size_bytes, sha256, storage_path, ed25519_sig, cms_verified, dedup_saved_bytes, verification_status, verified_at, created_by, created_at
		 FROM artifact_files WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ArtifactFile
	for rows.Next() {
		var f domain.ArtifactFile
		var cms int
		var va, ca string
		if err := rows.Scan(&f.TenantID, &f.AppID, &f.FileID, &f.Filename, &f.ContentType, &f.SizeBytes, &f.SHA256, &f.StoragePath, &f.Ed25519Sig, &cms, &f.DedupSavedBytes, &f.VerificationStatus, &va, &f.CreatedBy, &ca); err != nil {
			return nil, err
		}
		f.CMSVerified = cms != 0
		f.VerifiedAt, f.CreatedAt = parseTimePtr(va), parseTime(ca)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (r *Repo) ListArtifactReleases(ctx context.Context, scope domain.Scope) ([]domain.ArtifactRelease, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, release_id, name, version, file_id, status, notes, promoted_at, created_by, created_at
		 FROM artifact_releases WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ArtifactRelease
	for rows.Next() {
		var rel domain.ArtifactRelease
		var pa, ca string
		if err := rows.Scan(&rel.TenantID, &rel.AppID, &rel.ReleaseID, &rel.Name, &rel.Version, &rel.FileID, &rel.Status, &rel.Notes, &pa, &rel.CreatedBy, &ca); err != nil {
			return nil, err
		}
		rel.PromotedAt, rel.CreatedAt = parseTimePtr(pa), parseTime(ca)
		out = append(out, rel)
	}
	return out, rows.Err()
}

func (r *Repo) ListOCIRegistries(ctx context.Context, scope domain.Scope) ([]domain.OCIRegistry, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, registry_id, name, registry_url, username, insecure_tls, created_by, created_at, updated_at
		 FROM foundation_oci_registries WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.OCIRegistry
	for rows.Next() {
		var reg domain.OCIRegistry
		var ins int
		var ca, ua string
		if err := rows.Scan(&reg.TenantID, &reg.AppID, &reg.RegistryID, &reg.Name, &reg.RegistryURL, &reg.Username, &ins, &reg.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		reg.InsecureTLS = ins != 0
		reg.CreatedAt, reg.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, reg)
	}
	return out, rows.Err()
}

func (r *Repo) GetOCIRegistryWithSecret(ctx context.Context, scope domain.Scope, registryID string) (domain.OCIRegistry, string, error) {
	var reg domain.OCIRegistry
	var ins int
	var ca, ua string
	err := r.db.QueryRow(ctx,
		`SELECT tenant_id, app_id, registry_id, name, registry_url, username, password_cipher, insecure_tls, created_by, created_at, updated_at
		 FROM foundation_oci_registries WHERE tenant_id=? AND app_id=? AND registry_id=?`,
		scope.TenantID, scope.AppID, registryID,
	).Scan(&reg.TenantID, &reg.AppID, &reg.RegistryID, &reg.Name, &reg.RegistryURL, &reg.Username, &reg.PasswordCipher, &ins, &reg.CreatedBy, &ca, &ua)
	if err != nil {
		return domain.OCIRegistry{}, "", mapNotFound(err, "OCI 镜像仓库不存在")
	}
	reg.InsecureTLS = ins != 0
	reg.CreatedAt, reg.UpdatedAt = parseTime(ca), parseTime(ua)
	pass := ""
	if reg.PasswordCipher != "" && r.codec != nil {
		if pt, derr := r.codec.Open(reg.PasswordCipher, []byte(scope.TenantID+":"+scope.AppID+":oci:"+reg.RegistryID)); derr == nil {
			pass = string(pt)
		}
	}
	return reg, pass, nil
}

func (r *Repo) CreateOCIRegistry(ctx context.Context, scope domain.Scope, name, url, username, password string, insecureTLS bool, actorID string) (domain.OCIRegistry, error) {
	now := r.Now()
	nowStr := formatTime(now)
	rid := id.New("reg")
	cipher := ""
	if password != "" && r.codec != nil {
		ct, err := r.codec.Seal([]byte(password), []byte(scope.TenantID+":"+scope.AppID+":oci:"+rid))
		if err != nil {
			return domain.OCIRegistry{}, err
		}
		cipher = ct
	}
	reg := domain.OCIRegistry{
		TenantID: scope.TenantID, AppID: scope.AppID, RegistryID: rid, Name: name, RegistryURL: url,
		Username: username, PasswordCipher: cipher, InsecureTLS: insecureTLS, CreatedBy: actorID,
		CreatedAt: now, UpdatedAt: now,
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO foundation_oci_registries (tenant_id, app_id, registry_id, name, registry_url, username, password_cipher, insecure_tls, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		scope.TenantID, scope.AppID, rid, name, url, username, cipher, boolInt(insecureTLS), actorID, nowStr, nowStr,
	)
	if isUniqueViolation(err) {
		return domain.OCIRegistry{}, domain.NewError(domain.ErrAlreadyExists, "OCI_REGISTRY_EXISTS", "同名 OCI 镜像仓库已存在", nil)
	}
	return reg, err
}

func (r *Repo) CreateOCIJob(ctx context.Context, scope domain.Scope, job domain.OCIPushJob) (domain.OCIPushJob, error) {
	now := r.Now()
	nowStr := formatTime(now)
	if job.OCIJobID == "" {
		job.OCIJobID = id.New("oci")
	}
	job.TenantID, job.AppID = scope.TenantID, scope.AppID
	job.CreatedAt, job.UpdatedAt = now, now
	_, err := r.db.Exec(ctx,
		`INSERT INTO foundation_oci_jobs (tenant_id, app_id, oci_job_id, file_id, source_sha256, registry_id, target_image, expected_arch, detected_arch, detected_os, manifest_digest, layer_count, dry_run, status, error_message, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.TenantID, job.AppID, job.OCIJobID, job.FileID, job.SourceSHA256, job.RegistryID, job.TargetImage,
		job.ExpectedArch, job.DetectedArch, job.DetectedOS, job.ManifestDigest, job.LayerCount, boolInt(job.DryRun),
		job.Status, job.ErrorMessage, job.CreatedBy, nowStr, nowStr,
	)
	return job, err
}

func (r *Repo) UpdateOCIJobResult(ctx context.Context, scope domain.Scope, ociJobID, detectedArch, detectedOS, digest string, layers int, status, errMsg string) error {
	_, err := r.db.Exec(ctx,
		`UPDATE foundation_oci_jobs SET detected_arch=?, detected_os=?, manifest_digest=?, layer_count=?, status=?, error_message=?, updated_at=?
		 WHERE tenant_id=? AND app_id=? AND oci_job_id=?`,
		detectedArch, detectedOS, digest, layers, status, errMsg, r.NowStr(), scope.TenantID, scope.AppID, ociJobID,
	)
	return err
}

func (r *Repo) ListOCIJobs(ctx context.Context, scope domain.Scope) ([]domain.OCIPushJob, error) {
	rows, err := r.db.Query(ctx,
		`SELECT tenant_id, app_id, oci_job_id, file_id, source_sha256, registry_id, target_image, expected_arch, detected_arch, detected_os, manifest_digest, layer_count, dry_run, status, error_message, created_by, created_at, updated_at
		 FROM foundation_oci_jobs WHERE tenant_id=? AND app_id=? ORDER BY created_at DESC`,
		scope.TenantID, scope.AppID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.OCIPushJob
	for rows.Next() {
		var j domain.OCIPushJob
		var dry int
		var ca, ua string
		if err := rows.Scan(&j.TenantID, &j.AppID, &j.OCIJobID, &j.FileID, &j.SourceSHA256, &j.RegistryID, &j.TargetImage, &j.ExpectedArch, &j.DetectedArch, &j.DetectedOS, &j.ManifestDigest, &j.LayerCount, &dry, &j.Status, &j.ErrorMessage, &j.CreatedBy, &ca, &ua); err != nil {
			return nil, err
		}
		j.DryRun = dry != 0
		j.CreatedAt, j.UpdatedAt = parseTime(ca), parseTime(ua)
		out = append(out, j)
	}
	return out, rows.Err()
}
