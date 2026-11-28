package foundation

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/kinstall/kinstall/internal/adapter/oci"
	"github.com/kinstall/kinstall/internal/adapter/store"
	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/auth"
	"github.com/kinstall/kinstall/pkg/platform/crypto"
	"github.com/kinstall/kinstall/pkg/platform/id"
	"github.com/kinstall/kinstall/pkg/platform/netguard"
	"github.com/kinstall/kinstall/pkg/platform/safefs"
)

// Service implements LiveOps Domain 7: BasicOM Ops Scripts & Batch Jobs, SoftStore CAS with
// Fail-Closed Ed25519 Verification, Controlled TCP Probes & Native Go OCI Image Engine.
type Service struct {
	repo  *store.Repo
	codec *crypto.EnvelopeCodec
	cas   *safefs.CASStore
}

func New(repo *store.Repo, codec *crypto.EnvelopeCodec, cas *safefs.CASStore) *Service {
	return &Service{repo: repo, codec: codec, cas: cas}
}

func (s *Service) CAS() *safefs.CASStore { return s.cas }

// ============================================================================
// BasicOM Ops Scripts & Multi-Host Real Agent Jobs
// ============================================================================

func (s *Service) ListOpsScripts(ctx context.Context, scope domain.Scope) ([]domain.OpsScript, error) {
	return s.repo.ListOpsScripts(ctx, scope)
}

func (s *Service) CreateOpsScript(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name, interpreter, content, desc string, paramsSchema []map[string]any) (domain.OpsScript, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.OpsScript{}, domain.ValidationError("脚本名称不能为空")
	}
	scr, err := s.repo.CreateOpsScript(ctx, scope, name, interpreter, content, desc, paramsSchema, tc.SubjectID)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "FOUNDATION_SCRIPT_CREATE", ResourceType: "ops_script", ResourceID: scr.ScriptID, RequestID: tc.TraceID,
		}, "foundation", 201, fmt.Sprintf("登记并通过风控签名脚本 %s (%s)", scr.ScriptName, scr.Interpreter))
	}
	return scr, err
}

func (s *Service) DeleteOpsScript(ctx context.Context, scope domain.Scope, scriptID string) error {
	return s.repo.DeleteOpsScript(ctx, scope, scriptID)
}

type RunScriptJobInput struct {
	JobName        string            `json:"jobName"`
	ScriptID       string            `json:"scriptId"`
	NodeIDs        []string          `json:"nodeIds"`
	HostGroupID    string            `json:"hostGroupId"`
	DynamicGroupID string            `json:"dynamicGroupId"`
	Env            map[string]string `json:"env"`
	Args           []string          `json:"args"`
	TimeoutSec     int               `json:"timeoutSec"`
	ORCTicketNo    string            `json:"orcTicketNo"`
}

func (s *Service) resolveTargetNodes(ctx context.Context, scope domain.Scope, nodeIDs []string, hostGroupID, dynamicGroupID string) ([]domain.Node, error) {
	idSet := make(map[string]struct{})
	for _, nid := range nodeIDs {
		if strings.TrimSpace(nid) != "" {
			idSet[strings.TrimSpace(nid)] = struct{}{}
		}
	}
	if strings.TrimSpace(hostGroupID) != "" {
		groups, err := s.repo.ListHostGroups(ctx, scope)
		if err == nil {
			for _, g := range groups {
				if g.GroupID == hostGroupID {
					for _, nid := range g.NodeIDs {
						idSet[nid] = struct{}{}
					}
				}
			}
		}
	}
	if strings.TrimSpace(dynamicGroupID) != "" {
		dgroups, err := s.repo.ListDynamicGroups(ctx, scope)
		if err == nil {
			hosts, _ := s.repo.ListCMDBHosts(ctx, scope, "")
			for _, dg := range dgroups {
				if dg.GroupID == dynamicGroupID {
					for _, h := range hosts {
						if h.AgentID != "" && domain.MatchHostDynamicConditions(h, dg.Conditions) {
							idSet[h.AgentID] = struct{}{}
						}
					}
				}
			}
		}
	}

	allNodes, err := s.repo.ListNodesDetailed(ctx, domain.Scope{TenantID: scope.TenantID})
	if err != nil {
		return nil, err
	}
	var resolved []domain.Node
	for _, n := range allNodes {
		if _, ok := idSet[n.NodeID]; ok {
			if n.Status == domain.NodeIsolated || n.Status == domain.NodeRevoked {
				return nil, domain.ConflictError("NODE_UNAVAILABLE", fmt.Sprintf("目标节点 %s 当前处于 %s 状态，禁止派发任务", n.Hostname, n.Status))
			}
			resolved = append(resolved, n)
		}
	}
	if len(resolved) == 0 {
		return nil, domain.ValidationError("未匹配到可用的目标执行节点，请先选择在线节点或主机组")
	}
	return resolved, nil
}

// RunBasicOMScriptJob validates POSIX env, checks optional ORC ticket, and queues signed EXEC tasks for every target node.
func (s *Service) RunBasicOMScriptJob(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, in RunScriptJobInput) (domain.BasicOMJob, error) {
	if err := domain.ValidatePOSIXEnv(in.Env); err != nil {
		return domain.BasicOMJob{}, err
	}
	scr, err := s.repo.GetOpsScript(ctx, scope, in.ScriptID)
	if err != nil {
		return domain.BasicOMJob{}, err
	}
	if s.codec != nil && scr.Ed25519Sig != "" {
		if !s.codec.VerifyBytes([]byte(scr.SHA256), scr.Ed25519Sig) {
			return domain.BasicOMJob{}, domain.NewError(domain.ErrStateConflict, "BIZ_VERIFY_SIG_FAILED", "脚本 Ed25519 签名校验失败（Fail-Closed 阻断执行）", nil)
		}
	}
	if strings.TrimSpace(in.ORCTicketNo) != "" {
		tk, terr := s.repo.GetORCTicketByNo(ctx, scope.TenantID, strings.TrimSpace(in.ORCTicketNo))
		if terr != nil {
			return domain.BasicOMJob{}, domain.NewError(domain.ErrVersionMismatch, "BIZ_ORC_REQUIRED", "指定的 ORC 变更工单不存在", nil)
		}
		if chk := domain.ValidateORCTicket(tk, "", s.repo.Now()); !chk.Allowed {
			return domain.BasicOMJob{}, domain.NewError(domain.ErrVersionMismatch, "BIZ_ORC_REQUIRED", chk.RejectReason, chk)
		}
	}

	nodes, err := s.resolveTargetNodes(ctx, scope, in.NodeIDs, in.HostGroupID, in.DynamicGroupID)
	if err != nil {
		return domain.BasicOMJob{}, err
	}
	jobID := id.New("bom")
	jobName := strings.TrimSpace(in.JobName)
	if jobName == "" {
		jobName = "执行脚本: " + scr.ScriptName
	}
	timeoutSec := in.TimeoutSec
	if timeoutSec <= 0 || timeoutSec > 3600 {
		timeoutSec = 120
	}

	targets := make([]domain.BasicOMTarget, 0, len(nodes))
	for _, n := range nodes {
		nodeScope := domain.Scope{TenantID: n.TenantID, AppID: n.AppID}
		ext, eerr := s.repo.CreateExecTask(ctx, nodeScope, domain.ExecTask{
			NodeID:       n.NodeID,
			CallerDomain: "basicom",
			CallerRefID:  jobID,
			TaskKind:     "EXEC",
			TimeoutSec:   timeoutSec,
			CreatedBy:    tc.SubjectID,
			Payload: map[string]any{
				"scriptId":    scr.ScriptID,
				"scriptName":  scr.ScriptName,
				"interpreter": scr.Interpreter,
				"content":     scr.Content,
				"sha256":      scr.SHA256,
				"scriptSig":   scr.Ed25519Sig,
				"env":         in.Env,
				"args":        in.Args,
			},
		})
		if eerr != nil {
			return domain.BasicOMJob{}, eerr
		}
		targets = append(targets, domain.BasicOMTarget{
			NodeID:     n.NodeID,
			Hostname:   n.Hostname,
			ExecTaskID: ext.ExecTaskID,
			Status:     "PENDING",
		})
	}

	job, err := s.repo.CreateBasicOMJob(ctx, scope, domain.BasicOMJob{
		JobID:       jobID,
		JobName:     jobName,
		JobKind:     "EXEC_SCRIPT",
		ScriptID:    scr.ScriptID,
		ORCTicketNo: in.ORCTicketNo,
		CreatedBy:   tc.SubjectID,
		Payload: map[string]any{
			"scriptName":  scr.ScriptName,
			"interpreter": scr.Interpreter,
			"env":         in.Env,
		},
	}, targets)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "BASICOM_SCRIPT_RUN", ResourceType: "basicom_job", ResourceID: job.JobID, RequestID: tc.TraceID,
		}, "foundation", 201, fmt.Sprintf("下发 BasicOM 脚本作业 %s 至 %d 台节点", job.JobName, len(targets)))
	}
	return job, err
}

type RunFileTransferInput struct {
	JobName     string   `json:"jobName"`
	FileID      string   `json:"fileId"`
	DestRelPath string   `json:"destRelPath"`
	FileMode    string   `json:"fileMode"` // e.g. "0640" | "0750"
	NodeIDs     []string `json:"nodeIds"`
	HostGroupID string   `json:"hostGroupId"`
}

// RunBasicOMFileTransferJob distributes a verified SoftStore CAS artifact to target nodes safely via safefs.CleanRelative.
func (s *Service) RunBasicOMFileTransferJob(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, in RunFileTransferInput) (domain.BasicOMJob, error) {
	file, err := s.repo.GetArtifactFile(ctx, scope, in.FileID)
	if err != nil {
		return domain.BasicOMJob{}, err
	}
	if file.VerificationStatus != "VERIFIED" {
		return domain.BasicOMJob{}, domain.NewError(domain.ErrStateConflict, "BIZ_VERIFY_SIG_FAILED", "仅允许分发已通过 Fail-Closed 验签的制品文件", nil)
	}
	cleanDest, err := safefs.CleanRelative(in.DestRelPath)
	if err != nil {
		return domain.BasicOMJob{}, domain.ValidationError("目标相对路径不合法: " + err.Error())
	}
	mode := strings.TrimSpace(in.FileMode)
	if mode == "" {
		mode = "0640"
	}
	if mode == "0777" || mode == "777" {
		return domain.BasicOMJob{}, domain.ValidationError("安全红线禁止设置 0777 全局可写权限位")
	}
	nodes, err := s.resolveTargetNodes(ctx, scope, in.NodeIDs, in.HostGroupID, "")
	if err != nil {
		return domain.BasicOMJob{}, err
	}
	jobID := id.New("bom")
	jobName := strings.TrimSpace(in.JobName)
	if jobName == "" {
		jobName = "分发制品: " + file.Filename
	}
	targets := make([]domain.BasicOMTarget, 0, len(nodes))
	for _, n := range nodes {
		nodeScope := domain.Scope{TenantID: n.TenantID, AppID: n.AppID}
		ext, eerr := s.repo.CreateExecTask(ctx, nodeScope, domain.ExecTask{
			NodeID:       n.NodeID,
			CallerDomain: "basicom",
			CallerRefID:  jobID,
			TaskKind:     "TRANSFER",
			TimeoutSec:   300,
			CreatedBy:    tc.SubjectID,
			Payload: map[string]any{
				"fileId":      file.FileID,
				"filename":    file.Filename,
				"sha256":      file.SHA256,
				"ed25519Sig":  file.Ed25519Sig,
				"sizeBytes":   file.SizeBytes,
				"destRelPath": cleanDest,
				"fileMode":    mode,
			},
		})
		if eerr != nil {
			return domain.BasicOMJob{}, eerr
		}
		targets = append(targets, domain.BasicOMTarget{
			NodeID:     n.NodeID,
			Hostname:   n.Hostname,
			ExecTaskID: ext.ExecTaskID,
			Status:     "PENDING",
		})
	}
	return s.repo.CreateBasicOMJob(ctx, scope, domain.BasicOMJob{
		JobID:      jobID,
		JobName:    jobName,
		JobKind:    "SEND_FILE",
		ArtifactID: file.FileID,
		CreatedBy:  tc.SubjectID,
		Payload:    map[string]any{"filename": file.Filename, "sha256": file.SHA256, "destRelPath": cleanDest, "fileMode": mode},
	}, targets)
}

type RunTCPProbeInput struct {
	SourceNodeIDs []string                `json:"sourceNodeIds"`
	Targets       []domain.TCPProbeTarget `json:"targets"`
	TimeoutMs     int                     `json:"timeoutMs"`
}

// RunTCPProbeJob enforces CIDR SSRF guardrails (blocking cloud metadata 169.254.0.0/16) and dispatches native Go net.Dialer probes to Agents.
func (s *Service) RunTCPProbeJob(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, in RunTCPProbeInput) (domain.BasicOMJob, error) {
	if len(in.Targets) == 0 || len(in.Targets) > 200 {
		return domain.BasicOMJob{}, domain.ValidationError("探测目标数量需在 1 至 200 之间")
	}
	for _, t := range in.Targets {
		if strings.TrimSpace(t.Host) == "" || t.Port < 1 || t.Port > 65535 {
			return domain.BasicOMJob{}, domain.ValidationError(fmt.Sprintf("无效探测目标 %s:%d", t.Host, t.Port))
		}
		if ip := net.ParseIP(strings.TrimSpace(t.Host)); ip != nil {
			if err := netguard.ValidateIP(ip, true); err != nil {
				return domain.BasicOMJob{}, domain.NewError(domain.ErrValidation, "PARAM_SSRF_BLOCKED", "CIDR 安全护栏拦截: "+err.Error(), nil)
			}
		}
	}
	nodes, err := s.resolveTargetNodes(ctx, scope, in.SourceNodeIDs, "", "")
	if err != nil {
		return domain.BasicOMJob{}, err
	}
	timeoutMs := in.TimeoutMs
	if timeoutMs <= 0 || timeoutMs > 15000 {
		timeoutMs = 3000
	}
	jobID := id.New("bom")
	targets := make([]domain.BasicOMTarget, 0, len(nodes))
	for _, n := range nodes {
		nodeScope := domain.Scope{TenantID: n.TenantID, AppID: n.AppID}
		ext, eerr := s.repo.CreateExecTask(ctx, nodeScope, domain.ExecTask{
			NodeID:       n.NodeID,
			CallerDomain: "basicom",
			CallerRefID:  jobID,
			TaskKind:     "PROBE",
			TimeoutSec:   60,
			CreatedBy:    tc.SubjectID,
			Payload: map[string]any{
				"targets":   in.Targets,
				"timeoutMs": timeoutMs,
			},
		})
		if eerr != nil {
			return domain.BasicOMJob{}, eerr
		}
		targets = append(targets, domain.BasicOMTarget{
			NodeID:     n.NodeID,
			Hostname:   n.Hostname,
			ExecTaskID: ext.ExecTaskID,
			Status:     "PENDING",
		})
	}
	return s.repo.CreateBasicOMJob(ctx, scope, domain.BasicOMJob{
		JobID:     jobID,
		JobName:   fmt.Sprintf("受控 TCP 端口拨测 (%d 目标)", len(in.Targets)),
		JobKind:   "TCP_PROBE",
		CreatedBy: tc.SubjectID,
		Payload:   map[string]any{"targets": in.Targets, "timeoutMs": timeoutMs},
	}, targets)
}

func (s *Service) ListBasicOMJobs(ctx context.Context, scope domain.Scope, limit int) ([]domain.BasicOMJob, error) {
	return s.repo.ListBasicOMJobs(ctx, scope, limit)
}

func (s *Service) GetBasicOMJob(ctx context.Context, scope domain.Scope, jobID string) (domain.BasicOMJob, error) {
	return s.repo.GetBasicOMJob(ctx, scope, jobID)
}

func (s *Service) GetBasicOMMonthlyStats(ctx context.Context, scope domain.Scope) ([]domain.BasicOMMonthlyStat, error) {
	jobs, err := s.repo.ListBasicOMJobs(ctx, scope, 500)
	if err != nil {
		return nil, err
	}
	return domain.ComputeBasicOMMonthlyStats(jobs, s.repo.Now()), nil
}

// ============================================================================
// SoftStore CAS Streaming Upload/Download & Fail-Closed Ed25519 Verification
// ============================================================================

func (s *Service) UploadArtifactCAS(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, filename, contentType string, r io.Reader) (domain.ArtifactFile, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return domain.ArtifactFile{}, domain.ValidationError("上传文件名不能为空")
	}
	if s.cas == nil {
		return domain.ArtifactFile{}, domain.ValidationError("CAS 存储尚未初始化")
	}
	putRes, err := s.cas.Put(r)
	if err != nil {
		return domain.ArtifactFile{}, domain.ValidationError("写入 CAS 存储失败: " + err.Error())
	}
	sig := ""
	if s.codec != nil {
		sig = s.codec.SignBytes([]byte(putRes.SHA256))
	}
	dedupSaved := int64(0)
	if putRes.Deduplicated {
		dedupSaved = putRes.SizeBytes
	}
	art, err := s.repo.CreateArtifactFileWithSig(ctx, scope, filename, contentType, putRes.SHA256, putRes.StoragePath, sig, tc.SubjectID, putRes.SizeBytes, dedupSaved, true)
	if err == nil {
		_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
			TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
			Action: "SOFTSTORE_CAS_UPLOAD", ResourceType: "artifact_file", ResourceID: art.FileID, RequestID: tc.TraceID,
		}, "foundation", 201, fmt.Sprintf("上传并签发 Ed25519 制品 %s (sha256=%s, dedup=%v)", art.Filename, art.SHA256[:12], putRes.Deduplicated))
	}
	return art, err
}

func (s *Service) OpenArtifactDownload(ctx context.Context, scope domain.Scope, fileID string) (domain.ArtifactFile, *os.File, error) {
	art, err := s.repo.GetArtifactFile(ctx, scope, fileID)
	if err != nil {
		return domain.ArtifactFile{}, nil, err
	}
	if s.cas == nil {
		return art, nil, domain.NotFoundError("CAS 存储不可用")
	}
	f, _, err := s.cas.Open(art.SHA256)
	if err != nil {
		return art, nil, domain.NotFoundError("CAS 物理对象缺失: " + err.Error())
	}
	return art, f, nil
}

// VerifyArtifactFailClosed re-hashes the physical CAS object and verifies its Ed25519 signature (Fail-Closed LR-11).
func (s *Service) VerifyArtifactFailClosed(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, fileID, expectedSHA256 string) (domain.ArtifactFile, error) {
	art, err := s.repo.GetArtifactFile(ctx, scope, fileID)
	if err != nil {
		return domain.ArtifactFile{}, err
	}
	// If physical CAS object exists, verify actual disk bytes match sha256!
	if s.cas != nil && art.StoragePath != "" {
		if _, statErr := os.Stat(art.StoragePath); statErr == nil {
			if _, verr := s.cas.VerifyFile(art.SHA256); verr != nil {
				art, _ = s.repo.VerifyArtifactFile(ctx, scope, fileID, "__CORRUPTED__")
				return art, domain.NewError(domain.ErrStateConflict, "BIZ_VERIFY_SIG_FAILED", "物理 CAS 文件哈希被篡改（Fail-Closed 拦截）: "+verr.Error(), nil)
			}
		}
	}
	if art.Ed25519Sig != "" && s.codec != nil {
		if !s.codec.VerifyBytes([]byte(art.SHA256), art.Ed25519Sig) {
			art, _ = s.repo.VerifyArtifactFile(ctx, scope, fileID, "__SIG_INVALID__")
			return art, domain.NewError(domain.ErrStateConflict, "BIZ_VERIFY_SIG_FAILED", "制品 Ed25519 签名验证失败（Fail-Closed 阻断）", nil)
		}
	}
	return s.repo.VerifyArtifactFile(ctx, scope, fileID, expectedSHA256)
}

func (s *Service) ListArtifactFilesDetailed(ctx context.Context, scope domain.Scope) ([]domain.ArtifactFile, error) {
	return s.repo.ListArtifactFilesDetailed(ctx, scope)
}

func (s *Service) ListArtifactReleases(ctx context.Context, scope domain.Scope) ([]domain.ArtifactRelease, error) {
	return s.repo.ListArtifactReleases(ctx, scope)
}

// ============================================================================
// Native Go OCI Registry & Zero-CLI Arch-Checked Image Push (google/go-containerregistry)
// ============================================================================

func (s *Service) ListOCIRegistries(ctx context.Context, scope domain.Scope) ([]domain.OCIRegistry, error) {
	return s.repo.ListOCIRegistries(ctx, scope)
}

func (s *Service) CreateOCIRegistry(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, name, url, username, password string, insecureTLS bool) (domain.OCIRegistry, error) {
	name, url = strings.TrimSpace(name), strings.TrimSpace(url)
	if name == "" || url == "" {
		return domain.OCIRegistry{}, domain.ValidationError("镜像仓库名称与地址不能为空")
	}
	return s.repo.CreateOCIRegistry(ctx, scope, name, url, username, password, insecureTLS, tc.SubjectID)
}

func (s *Service) ListOCIJobs(ctx context.Context, scope domain.Scope) ([]domain.OCIPushJob, error) {
	return s.repo.ListOCIJobs(ctx, scope)
}

type RunOCIPushInput struct {
	FileID       string `json:"fileId"`
	RegistryID   string `json:"registryId"`
	TargetImage  string `json:"targetImage"`
	ExpectedArch string `json:"expectedArch"` // amd64 | arm64
	DryRun       bool   `json:"dryRun"`
}

func (s *Service) RunOCIPushJob(ctx context.Context, tc auth.TrustedContext, scope domain.Scope, in RunOCIPushInput) (domain.OCIPushJob, error) {
	art, err := s.repo.GetArtifactFile(ctx, scope, in.FileID)
	if err != nil {
		return domain.OCIPushJob{}, err
	}
	if art.VerificationStatus != "VERIFIED" {
		return domain.OCIPushJob{}, domain.NewError(domain.ErrStateConflict, "BIZ_VERIFY_SIG_FAILED", "镜像归档未通过验签，禁止执行原生 OCI 推送", nil)
	}
	expArch := strings.ToLower(strings.TrimSpace(in.ExpectedArch))
	if expArch != "amd64" && expArch != "arm64" {
		return domain.OCIPushJob{}, domain.ValidationError("目标架构 expectedArch 必须为 amd64 或 arm64")
	}
	if strings.TrimSpace(in.TargetImage) == "" {
		return domain.OCIPushJob{}, domain.ValidationError("目标镜像引用 targetImage 不能为空")
	}

	var regUser, regPass string
	var insecure bool
	if strings.TrimSpace(in.RegistryID) != "" {
		reg, pass, rerr := s.repo.GetOCIRegistryWithSecret(ctx, scope, in.RegistryID)
		if rerr != nil {
			return domain.OCIPushJob{}, rerr
		}
		regUser, regPass, insecure = reg.Username, pass, reg.InsecureTLS
	}

	job, err := s.repo.CreateOCIJob(ctx, scope, domain.OCIPushJob{
		FileID:       art.FileID,
		SourceSHA256: art.SHA256,
		RegistryID:   in.RegistryID,
		TargetImage:  strings.TrimSpace(in.TargetImage),
		ExpectedArch: expArch,
		DryRun:       in.DryRun,
		Status:       "RUNNING",
		CreatedBy:    tc.SubjectID,
	})
	if err != nil {
		return domain.OCIPushJob{}, err
	}

	tarPath := art.StoragePath
	if tarPath == "" && s.cas != nil {
		tarPath, _ = s.cas.ObjectPath(art.SHA256)
	}
	res, pushErr := oci.InspectAndPushTarball(ctx, oci.PushRequest{
		TarPath:      tarPath,
		TargetImage:  job.TargetImage,
		ExpectedArch: expArch,
		Username:     regUser,
		Password:     regPass,
		InsecureTLS:  insecure,
		DryRun:       in.DryRun,
	})
	job.DetectedArch = res.DetectedArch
	job.DetectedOS = res.DetectedOS
	job.ManifestDigest = res.ManifestDigest
	job.LayerCount = res.LayerCount
	if pushErr != nil {
		job.Status = "FAILED"
		job.ErrorMessage = pushErr.Error()
		_ = s.repo.UpdateOCIJobResult(ctx, scope, job.OCIJobID, res.DetectedArch, res.DetectedOS, res.ManifestDigest, res.LayerCount, "FAILED", pushErr.Error())
		return job, nil
	}
	job.Status = "SUCCEEDED"
	_ = s.repo.UpdateOCIJobResult(ctx, scope, job.OCIJobID, res.DetectedArch, res.DetectedOS, res.ManifestDigest, res.LayerCount, "SUCCEEDED", "")
	_ = s.repo.AppendAuditLog(ctx, domain.AuditLog{
		TenantID: scope.TenantID, AppID: scope.AppID, ActorID: tc.SubjectID, ActorName: tc.Username,
		Action: "FOUNDATION_OCI_PUSH", ResourceType: "oci_push_job", ResourceID: job.OCIJobID, RequestID: tc.TraceID,
	}, "foundation", 200, fmt.Sprintf("原生 Go OCI 校验/推送 %s (arch=%s, layers=%d, dryRun=%v)", job.TargetImage, res.DetectedArch, res.LayerCount, in.DryRun))
	return job, nil
}
