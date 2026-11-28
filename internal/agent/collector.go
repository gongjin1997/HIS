package agent

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/kinstall/kinstall/internal/domain"
)

// CollectHostMetrics gathers genuine read-only Linux host telemetry from /proc and statfs (zero shell calls).
func CollectHostMetrics() domain.HostMetrics {
	m := domain.HostMetrics{
		OSInfo:        readOSPrettyName(),
		KernelVersion: readKernelRelease(),
		CPUCores:      runtime.NumCPU(),
	}
	totalMB, availMB := readMemInfoMB()
	m.MemoryTotalMB = totalMB
	if totalMB >= availMB {
		m.MemoryUsedMB = totalMB - availMB
	}
	diskTotalGB, diskUsedGB := readRootDiskGB()
	m.DiskTotalGB = diskTotalGB
	m.DiskUsedGB = diskUsedGB
	m.Load1 = readLoad1()
	m.UptimeSec = readUptimeSec()
	return m
}

// CollectCMDBFacts executes only whitelisted read-only Linux host discovery plugins (LiveOps LR-12).
// Never reads /etc/shadow or executes arbitrary scripts.
func CollectCMDBFacts(plugins []string) map[string]any {
	want := make(map[string]bool, len(plugins))
	for _, p := range plugins {
		want[strings.TrimSpace(p)] = true
	}
	if len(want) == 0 {
		for _, p := range domain.AllowedCollectorPlugins {
			want[p] = true
		}
	}
	metrics := CollectHostMetrics()
	out := map[string]any{
		"os_arch":        runtime.GOOS + "/" + runtime.GOARCH,
		"os_info":        metrics.OSInfo,
		"kernel_version": metrics.KernelVersion,
		"cpu_cores":      metrics.CPUCores,
		"memory_mb":      metrics.MemoryTotalMB,
		"disk_gb":        metrics.DiskTotalGB,
		"load1":          metrics.Load1,
		"uptime_sec":     metrics.UptimeSec,
	}
	if want["process_scan"] {
		out["processes"] = scanRunningProcesses(60)
	}
	if want["os_users"] {
		out["system_users"] = scanPasswdUsers(80)
	}
	return out
}

func readOSPrettyName() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return runtime.GOOS + "/" + runtime.GOARCH
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"'")
		}
	}
	return runtime.GOOS + "/" + runtime.GOARCH
}

func readKernelRelease() string {
	raw, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func readMemInfoMB() (totalMB, availMB int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalMB = v / 1024
		case "MemAvailable:":
			availMB = v / 1024
		}
	}
	return totalMB, availMB
}

func readRootDiskGB() (totalGB, usedGB int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, 0
	}
	bsize := uint64(st.Bsize) // #nosec G115 -- positive filesystem block size
	total := (st.Blocks * bsize) / (1 << 30)
	free := (st.Bavail * bsize) / (1 << 30)
	used := uint64(0)
	if total >= free {
		used = total - free
	}
	return int64(total), int64(used) // #nosec G115 -- GB count fits in int64
}

func readLoad1() float64 {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return v
}

func readUptimeSec() int64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return int64(v)
}

func scanRunningProcesses(limit int) []map[string]any {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		commRaw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(commRaw))
		cmdRaw, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		cmdLine := strings.TrimSpace(strings.ReplaceAll(string(cmdRaw), "\x00", " "))
		if len(cmdLine) > 180 {
			cmdLine = cmdLine[:180]
		}
		if cmdLine == "" {
			cmdLine = "[" + comm + "]"
		}
		out = append(out, map[string]any{
			"proc_name":   comm,
			"pid":         pid,
			"listen_port": 0,
			"run_user":    readProcUID(e.Name()),
			"cmd_line":    cmdLine,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func readProcUID(pidStr string) string {
	f, err := os.Open(filepath.Join("/proc", pidStr, "status"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "Uid:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				return "uid:" + fields[1]
			}
		}
	}
	return ""
}

// scanPasswdUsers reads public non-secret /etc/passwd metadata (NEVER touches /etc/shadow).
func scanPasswdUsers(limit int) []map[string]any {
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 7 {
			continue
		}
		uid, _ := strconv.Atoi(parts[2])
		gid, _ := strconv.Atoi(parts[3])
		kind := "system"
		if uid == 0 {
			kind = "root"
		} else if uid >= 1000 && uid < 65534 {
			kind = "app"
		}
		out = append(out, map[string]any{
			"os_username":  parts[0],
			"uid":          uid,
			"gid":          gid,
			"home_dir":     parts[5],
			"shell":        parts[6],
			"account_kind": kind,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}
