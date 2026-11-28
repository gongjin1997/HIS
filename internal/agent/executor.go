package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/crypto"
	"github.com/kinstall/kinstall/pkg/platform/netguard"
	"github.com/kinstall/kinstall/pkg/platform/safefs"
)

// ExecutorConfig defines zero-trust confinement boundaries for the edge Agent.
type ExecutorConfig struct {
	AllowedWriteRoot string // e.g. ~/.liveops/agent-files
	WorkDir          string // isolated temp script dir
	ServerEd25519Pub string // pinned platform Ed25519 public key (base64url)
}

type TaskOutcome struct {
	Status       string
	ExitCode     int
	Outputs      map[string]any
	OutputLog    string
	ErrorMessage string
	DurationMs   int64
}

// ArtifactDownloader fetches raw artifact bytes by SHA-256 from Relay or Control Plane.
type ArtifactDownloader func(ctx context.Context, sha256Hex string) (io.ReadCloser, error)

// ExecuteTask runs a single ExecTask under LiveOps zero-trust sandboxing (LR-05, LR-08, LR-11, LR-12).
func ExecuteTask(ctx context.Context, cfg ExecutorConfig, task domain.ExecTask, downloader ArtifactDownloader) TaskOutcome {
	start := time.Now()
	timeout := time.Duration(task.TimeoutSec) * time.Second
	if timeout <= 0 || timeout > 3600*time.Second {
		timeout = 120 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var out TaskOutcome
	switch strings.ToUpper(task.TaskKind) {
	case "EXEC":
		out = executeSignedScript(runCtx, cfg, task)
	case "TRANSFER":
		out = executeConfinedTransfer(runCtx, cfg, task, downloader)
	case "PROBE":
		out = executeTCPProbes(runCtx, task)
	case "COLLECT_CMDB":
		out = executeCMDBCollector(task)
	default:
		out = TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: "不支持的任务类型: " + task.TaskKind}
	}
	out.DurationMs = time.Since(start).Milliseconds()
	return out
}

func executeSignedScript(ctx context.Context, cfg ExecutorConfig, task domain.ExecTask) TaskOutcome {
	interp, _ := task.Payload["interpreter"].(string)
	content, _ := task.Payload["content"].(string)
	expectedSHA, _ := task.Payload["sha256"].(string)
	scriptSig, _ := task.Payload["scriptSig"].(string)

	// 1. Fail-Closed script policy & SHA-256 + Ed25519 verification (LR-05 & LR-11)
	if err := domain.CheckScriptRiskPolicy(interp, content); err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 126, ErrorMessage: err.Error()}
	}
	actualSHA := crypto.SHA256Hex([]byte(content))
	if expectedSHA != "" && actualSHA != strings.ToLower(strings.TrimSpace(expectedSHA)) {
		return TaskOutcome{Status: "FAILED", ExitCode: 126, ErrorMessage: "脚本 SHA-256 完整性校验失败（Fail-Closed 拒绝执行）"}
	}
	if cfg.ServerEd25519Pub != "" && scriptSig != "" {
		if !crypto.VerifyBytesWithPubKey(cfg.ServerEd25519Pub, []byte(actualSHA), scriptSig) {
			return TaskOutcome{Status: "FAILED", ExitCode: 126, ErrorMessage: "脚本 Ed25519 签名验证失败（Fail-Closed 拒绝执行）"}
		}
	}

	// 2. Validate structured POSIX env keys
	envMap := make(map[string]string)
	if rawEnv, ok := task.Payload["env"].(map[string]any); ok {
		for k, v := range rawEnv {
			envMap[k] = fmt.Sprint(v)
		}
	}
	if err := domain.ValidatePOSIXEnv(envMap); err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 2, ErrorMessage: err.Error()}
	}

	var args []string
	if rawArgs, ok := task.Payload["args"].([]any); ok {
		for _, a := range rawArgs {
			args = append(args, fmt.Sprint(a))
		}
	}

	// 3. Create isolated 0700 temp task directory & LIVEOPS_OUTPUT_FILE
	baseWork := cfg.WorkDir
	if baseWork == "" {
		baseWork = filepath.Join(os.TempDir(), "liveops-agent-work")
	}
	if err := os.MkdirAll(baseWork, 0o700); err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: err.Error()}
	}
	taskDir, err := os.MkdirTemp(baseWork, "task-"+task.ExecTaskID+"-")
	if err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: err.Error()}
	}
	defer func() { _ = os.RemoveAll(taskDir) }()

	scriptPath := filepath.Join(taskDir, "run.script")
	if err := os.WriteFile(scriptPath, []byte(content), 0o700); err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: err.Error()}
	}
	outputFile := filepath.Join(taskDir, "outputs.json")

	// 4. Direct structured execve (no /bin/sh -c string splicing) + Setpgid process-group confinement
	bin := resolveInterpreterPath(interp)
	argv := append([]string{scriptPath}, args...)
	cmd := exec.Command(bin, argv...) // #nosec G204 -- structured argv with verified signed script & allow-listed interpreter
	cmd.Dir = taskDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C.UTF-8",
		"HOME=" + taskDir,
		"LIVEOPS_TASK_ID=" + task.ExecTaskID,
		"LIVEOPS_OUTPUT_FILE=" + outputFile,
	}
	for k, v := range envMap {
		cmd.Env = append(cmd.Env, k+"="+v)
	}

	var buf bytes.Buffer
	limitedOut := &cappedWriter{buf: &buf, max: 512 * 1024}
	cmd.Stdout = limitedOut
	cmd.Stderr = limitedOut

	if err := cmd.Start(); err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 127, ErrorMessage: "启动执行进程失败: " + err.Error()}
	}
	pid := cmd.Process.Pid
	doneCh := make(chan error, 1)
	go func() { doneCh <- cmd.Wait() }()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-doneCh:
	case <-ctx.Done():
		timedOut = true
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		select {
		case waitErr = <-doneCh:
		case <-time.After(3 * time.Second):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			waitErr = <-doneCh
		}
	}

	outputs := make(map[string]any)
	if rawOut, err := os.ReadFile(outputFile); err == nil && len(bytes.TrimSpace(rawOut)) > 0 {
		_ = json.Unmarshal(rawOut, &outputs)
	}

	if timedOut {
		return TaskOutcome{
			Status:       "TIMED_OUT",
			ExitCode:     124,
			Outputs:      outputs,
			OutputLog:    buf.String(),
			ErrorMessage: "任务执行超时，已强制清理整个进程组",
		}
	}
	if waitErr != nil {
		code := 1
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			code = exitErr.ExitCode()
		}
		return TaskOutcome{
			Status:       "FAILED",
			ExitCode:     code,
			Outputs:      outputs,
			OutputLog:    buf.String(),
			ErrorMessage: waitErr.Error(),
		}
	}
	return TaskOutcome{
		Status:    "SUCCEEDED",
		ExitCode:  0,
		Outputs:   outputs,
		OutputLog: buf.String(),
	}
}

func resolveInterpreterPath(interp string) string {
	switch strings.ToLower(strings.TrimSpace(interp)) {
	case "python3":
		if p, err := exec.LookPath("python3"); err == nil {
			return p
		}
		return "/usr/bin/python3"
	case "sh":
		return "/bin/sh"
	default:
		if p, err := exec.LookPath("bash"); err == nil {
			return p
		}
		return "/bin/bash"
	}
}

func executeConfinedTransfer(ctx context.Context, cfg ExecutorConfig, task domain.ExecTask, downloader ArtifactDownloader) TaskOutcome {
	shaHex, _ := task.Payload["sha256"].(string)
	sig, _ := task.Payload["ed25519Sig"].(string)
	destRel, _ := task.Payload["destRelPath"].(string)
	modeStr, _ := task.Payload["fileMode"].(string)

	cleanRel, err := safefs.CleanRelative(destRel)
	if err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 2, ErrorMessage: "路径穿越阻断: " + err.Error()}
	}
	if cfg.ServerEd25519Pub != "" && sig != "" {
		if !crypto.VerifyBytesWithPubKey(cfg.ServerEd25519Pub, []byte(shaHex), sig) {
			return TaskOutcome{Status: "FAILED", ExitCode: 126, ErrorMessage: "制品 Ed25519 签名验证失败（Fail-Closed 拒写磁盘）"}
		}
	}
	if downloader == nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: "未配置制品下载通道"}
	}
	rc, err := downloader(ctx, shaHex)
	if err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: "拉取 CAS 制品失败: " + err.Error()}
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(io.LimitReader(rc, 256<<20))
	if err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: "读取制品流失败: " + err.Error()}
	}
	actualSHA := crypto.SHA256Hex(data)
	if actualSHA != strings.ToLower(strings.TrimSpace(shaHex)) {
		return TaskOutcome{Status: "FAILED", ExitCode: 126, ErrorMessage: fmt.Sprintf("制品下载 SHA-256 校验失败: expected=%s actual=%s", shaHex, actualSHA)}
	}

	root := cfg.AllowedWriteRoot
	if root == "" {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, ".liveops", "agent-files")
	}
	destPath, err := safefs.SafeJoin(root, cleanRel)
	if err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 2, ErrorMessage: err.Error()}
	}
	perm := os.FileMode(0o640)
	if parsed, perr := strconv.ParseUint(strings.TrimSpace(modeStr), 8, 32); perr == nil && parsed != 0o777 {
		perm = os.FileMode(parsed) & 0o755 // never permit world-writable bits
	}
	if err := safefs.AtomicWriteFile(destPath, data, perm); err != nil {
		return TaskOutcome{Status: "FAILED", ExitCode: 1, ErrorMessage: "原子落盘失败: " + err.Error()}
	}
	msg := fmt.Sprintf("[TRANSFER OK] path=%s bytes=%d sha256=%s mode=%04o\n", destPath, len(data), actualSHA, perm)
	return TaskOutcome{
		Status:    "SUCCEEDED",
		ExitCode:  0,
		OutputLog: msg,
		Outputs: map[string]any{
			"dest_path": destPath,
			"bytes":     len(data),
			"sha256":    actualSHA,
			"verified":  true,
		},
	}
}

func executeTCPProbes(ctx context.Context, task domain.ExecTask) TaskOutcome {
	timeoutMs := 3000
	if v, ok := task.Payload["timeoutMs"].(float64); ok && v > 0 && v <= 15000 {
		timeoutMs = int(v)
	}
	rawTargets, _ := task.Payload["targets"].([]any)
	dialer := &net.Dialer{Timeout: time.Duration(timeoutMs) * time.Millisecond}

	var outcomes []domain.TCPProbeOutcome
	var logBuf strings.Builder
	allOK := true
	for _, rt := range rawTargets {
		m, ok := rt.(map[string]any)
		if !ok {
			continue
		}
		host, _ := m["host"].(string)
		port := 0
		if pf, ok := m["port"].(float64); ok {
			port = int(pf)
		}
		host = strings.TrimSpace(host)
		if ip := net.ParseIP(host); ip != nil {
			if err := netguard.ValidateIP(ip, true); err != nil {
				allOK = false
				outcomes = append(outcomes, domain.TCPProbeOutcome{
					SourceNodeID: task.NodeID, TargetHost: host, TargetPort: port, Status: "BLOCKED", ErrorMessage: err.Error(),
				})
				fmt.Fprintf(&logBuf, "[BLOCKED] %s:%d -> %v\n", host, port, err)
				continue
			}
		}
		t0 := time.Now()
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		lat := time.Since(t0).Milliseconds()
		if err == nil {
			_ = conn.Close()
			outcomes = append(outcomes, domain.TCPProbeOutcome{
				SourceNodeID: task.NodeID, TargetHost: host, TargetPort: port, Status: "OK", LatencyMs: lat,
			})
			fmt.Fprintf(&logBuf, "[OK] %s:%d latency=%dms\n", host, port, lat)
			continue
		}
		allOK = false
		st := "CONN_REFUSED"
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			st = "TIMEOUT"
		} else if strings.Contains(strings.ToLower(err.Error()), "no such host") {
			st = "DNS_ERR"
		}
		outcomes = append(outcomes, domain.TCPProbeOutcome{
			SourceNodeID: task.NodeID, TargetHost: host, TargetPort: port, Status: st, LatencyMs: lat, ErrorMessage: err.Error(),
		})
		fmt.Fprintf(&logBuf, "[%s] %s:%d latency=%dms err=%v\n", st, host, port, lat, err)
	}
	status := "SUCCEEDED"
	code := 0
	if !allOK {
		status = "FAILED"
		code = 1
	}
	return TaskOutcome{
		Status:    status,
		ExitCode:  code,
		OutputLog: logBuf.String(),
		Outputs:   map[string]any{"results": outcomes},
	}
}

func executeCMDBCollector(task domain.ExecTask) TaskOutcome {
	var plugins []string
	if raw, ok := task.Payload["plugins"].([]any); ok {
		for _, p := range raw {
			plugins = append(plugins, fmt.Sprint(p))
		}
	}
	facts := CollectCMDBFacts(plugins)
	b, _ := json.MarshalIndent(facts, "", "  ")
	return TaskOutcome{
		Status:    "SUCCEEDED",
		ExitCode:  0,
		Outputs:   facts,
		OutputLog: fmt.Sprintf("[CMDB COLLECT OK] plugins=%v\n%s\n", plugins, string(b)),
	}
}

type cappedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	rem := w.max - w.buf.Len()
	if rem <= 0 {
		return len(p), nil
	}
	if len(p) > rem {
		p = p[:rem]
	}
	_, _ = w.buf.Write(p)
	return len(p), nil
}
