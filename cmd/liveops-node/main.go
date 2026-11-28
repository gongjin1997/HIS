package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/kinstall/kinstall/internal/agent"
	"github.com/kinstall/kinstall/internal/domain"
	"github.com/kinstall/kinstall/pkg/platform/audit"
	"github.com/kinstall/kinstall/pkg/platform/safefs"
)

const agentVersion = "liveops-node/2.0.0"

type nodeState struct {
	NodeID     string `json:"node_id"`
	Credential string `json:"credential"`
	ServerURL  string `json:"server_url"`
	Hostname   string `json:"hostname"`
	PubKey     string `json:"ed25519_pub,omitempty"`
}

func main() {
	serverURL := flag.String("server", "http://127.0.0.1:8080", "LiveOps API or Relay base URL")
	enrollToken := flag.String("enroll-token", "", "One-time enrollment token (lo_enr_...)")
	statePath := flag.String("state-file", defaultStatePath(), "Path to persist zero-trust node credentials")
	allowedRoot := flag.String("allowed-root", defaultAllowedRoot(), "Confined root directory for atomic file transfers")
	hostname := flag.String("hostname", defaultHostname(), "Reported node hostname")
	ipAddr := flag.String("ip", "127.0.0.1", "Reported node IP address")
	zone := flag.String("zone", "dc-a", "Network zone / availability zone")
	relayID := flag.String("relay-id", "", "Upstream Relay ID if connected via liveops-relay")
	interval := flag.Duration("heartbeat", 15*time.Second, "Heartbeat interval")
	pollInterval := flag.Duration("poll", 1200*time.Millisecond, "Outbound task poll interval")
	once := flag.Bool("once", false, "Enroll / send single heartbeat and exit (useful for smoke tests)")
	flag.Parse()

	logger := slog.New(audit.NewRedactingHandler(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	client := &http.Client{Timeout: 30 * time.Second}
	base := strings.TrimRight(*serverURL, "/")

	st, err := loadState(*statePath)
	if err != nil || st.NodeID == "" || st.Credential == "" {
		if strings.TrimSpace(*enrollToken) == "" {
			logger.Error("node not enrolled and --enroll-token not supplied")
			os.Exit(1)
		}
		st, err = enroll(client, base, *enrollToken, *hostname, *ipAddr)
		if err != nil {
			logger.Error("node enrollment failed", "err", err)
			os.Exit(1)
		}
		if werr := saveState(*statePath, st); werr != nil {
			logger.Error("persist node state failed", "err", werr)
			os.Exit(1)
		}
		logger.Info("zero-trust node enrolled", "nodeId", st.NodeID, "hostname", st.Hostname, "zone", *zone)
	}

	if err := sendHeartbeat(client, base, st, *ipAddr, *zone, *relayID); err != nil {
		logger.Error("initial heartbeat failed", "nodeId", st.NodeID, "err", err)
		if *once {
			os.Exit(1)
		}
	} else {
		logger.Info("heartbeat acknowledged with real host metrics", "nodeId", st.NodeID, "zone", *zone)
	}

	if *once {
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hbTicker := time.NewTicker(*interval)
	defer hbTicker.Stop()
	pollTicker := time.NewTicker(*pollInterval)
	defer pollTicker.Stop()

	execCfg := agent.ExecutorConfig{
		AllowedWriteRoot: *allowedRoot,
		ServerEd25519Pub: st.PubKey,
	}
	downloader := func(dctx context.Context, sha256Hex string) (io.ReadCloser, error) {
		req, err := http.NewRequestWithContext(dctx, http.MethodGet, base+"/api/v1/nodes/"+st.NodeID+"/artifacts/"+sha256Hex, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+st.Credential)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			return nil, fmt.Errorf("artifact download HTTP %d: %s", resp.StatusCode, string(raw))
		}
		return resp.Body, nil
	}

	logger.Info("liveops-node zero-trust execution loop started", "nodeId", st.NodeID, "allowedRoot", *allowedRoot)
	for {
		select {
		case <-ctx.Done():
			logger.Info("liveops-node shutting down gracefully", "nodeId", st.NodeID)
			return
		case <-hbTicker.C:
			if err := sendHeartbeat(client, base, st, *ipAddr, *zone, *relayID); err != nil {
				logger.Warn("heartbeat error", "nodeId", st.NodeID, "err", err)
			}
		case <-pollTicker.C:
			task, err := pollNextTask(ctx, client, base, st)
			if err != nil || task == nil {
				continue
			}
			logger.Info("claimed zero-trust exec task", "taskId", task.ExecTaskID, "kind", task.TaskKind)
			go func(t domain.ExecTask) {
				out := agent.ExecuteTask(ctx, execCfg, t, downloader)
				if cerr := reportTaskComplete(ctx, client, base, st, t.ExecTaskID, out); cerr != nil {
					logger.Error("report task completion failed", "taskId", t.ExecTaskID, "err", cerr)
				} else {
					logger.Info("completed exec task", "taskId", t.ExecTaskID, "status", out.Status, "exitCode", out.ExitCode, "ms", out.DurationMs)
				}
			}(*task)
		}
	}
}

func defaultStatePath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".liveops", "node-state.json")
}

func defaultAllowedRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".liveops", "agent-files")
}

func defaultHostname() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "liveops-edge-node"
	}
	return h
}

func loadState(path string) (nodeState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nodeState{}, err
	}
	var st nodeState
	err = json.Unmarshal(raw, &st)
	return st, err
}

func saveState(path string, st nodeState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return safefs.AtomicWriteFile(path, raw, 0o600)
}

func enroll(client *http.Client, base, token, hostname, ip string) (nodeState, error) {
	body, _ := json.Marshal(map[string]any{
		"enrollToken":  token,
		"hostname":     hostname,
		"ipAddress":    ip,
		"osArch":       runtime.GOOS + "/" + runtime.GOARCH,
		"agentVersion": agentVersion,
	})
	resp, err := client.Post(base+"/api/v1/nodes/enroll", "application/json", bytes.NewReader(body))
	if err != nil {
		return nodeState{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		return nodeState{}, fmt.Errorf("enroll HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out struct {
		Node struct {
			NodeID   string `json:"node_id"`
			Hostname string `json:"hostname"`
		} `json:"node"`
		Credential string `json:"credential"`
		PubKey     string `json:"ed25519PublicKey"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nodeState{}, err
	}
	return nodeState{
		NodeID:     out.Node.NodeID,
		Credential: out.Credential,
		ServerURL:  base,
		Hostname:   out.Node.Hostname,
		PubKey:     out.PubKey,
	}, nil
}

func sendHeartbeat(client *http.Client, base string, st nodeState, ip, zone, relayID string) error {
	body, _ := json.Marshal(map[string]any{
		"ipAddress":    ip,
		"agentVersion": agentVersion,
		"zone":         zone,
		"relayId":      relayID,
		"metrics":      agent.CollectHostMetrics(),
	})
	req, err := http.NewRequest(http.MethodPost, base+"/api/v1/nodes/"+st.NodeID+"/heartbeat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+st.Credential)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("heartbeat HTTP %d: %s", resp.StatusCode, string(raw))
	}
	return nil
}

func pollNextTask(ctx context.Context, client *http.Client, base string, st nodeState) (*domain.ExecTask, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/nodes/"+st.NodeID+"/tasks/poll", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+st.Credential)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("poll HTTP %d", resp.StatusCode)
	}
	var out struct {
		Task *domain.ExecTask `json:"task"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out.Task, nil
}

func reportTaskComplete(ctx context.Context, client *http.Client, base string, st nodeState, taskID string, outcome agent.TaskOutcome) error {
	body, _ := json.Marshal(map[string]any{
		"status":       outcome.Status,
		"exitCode":     outcome.ExitCode,
		"outputs":      outcome.Outputs,
		"outputLog":    outcome.OutputLog,
		"errorMessage": outcome.ErrorMessage,
		"durationMs":   outcome.DurationMs,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v1/nodes/"+st.NodeID+"/tasks/"+taskID+"/complete", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+st.Credential)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("complete HTTP %d: %s", resp.StatusCode, string(raw))
	}
	return nil
}
