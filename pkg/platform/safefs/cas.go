package safefs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// CleanRelative strictly validates and cleans a relative artifact/kitting path (LiveOps 03.5 / LR-08).
// Rejects null bytes, backslashes, absolute paths, and any '..' path traversal segment.
func CleanRelative(raw string) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", errors.New("path contains null byte")
	}
	if strings.ContainsRune(raw, '\\') {
		return "", errors.New("path contains disallowed backslash")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty relative path")
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("absolute path disallowed: %q", raw)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal segment disallowed: %q", raw)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("invalid relative path: %q", raw)
	}
	return cleaned, nil
}

// CASPutResult describes an immutable content-addressed artifact stored on disk.
type CASPutResult struct {
	SHA256       string
	SizeBytes    int64
	StoragePath  string
	Deduplicated bool
}

// CASStore provides immutable SHA-256 content-addressed storage (sha256/{aa}/{bb}/{hash}) with streaming I/O.
type CASStore struct {
	RootDir  string
	MaxBytes int64
}

func NewCASStore(rootDir string, maxBytes int64) *CASStore {
	if maxBytes <= 0 {
		maxBytes = 512 << 20 // 512 MiB default cap
	}
	return &CASStore{RootDir: rootDir, MaxBytes: maxBytes}
}

// ObjectPath returns the canonical anchored filesystem path for a validated lowercase 64-hex SHA-256 digest.
func (c *CASStore) ObjectPath(sha256Hex string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(h) != 64 {
		return "", errors.New("invalid sha256 digest length")
	}
	if _, err := hex.DecodeString(h); err != nil {
		return "", errors.New("invalid sha256 hex")
	}
	rel := filepath.Join("sha256", h[0:2], h[2:4], h)
	return SafeJoin(c.RootDir, rel)
}

// Put streams content from r into a temporary file while computing SHA-256, then atomically commits to CAS.
func (c *CASStore) Put(r io.Reader) (*CASPutResult, error) {
	tmpDir := filepath.Join(c.RootDir, ".tmp")
	if err := os.MkdirAll(tmpDir, 0o750); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(tmpDir, "cas-upload-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	limited := io.LimitReader(r, c.MaxBytes+1)
	n, err := io.Copy(io.MultiWriter(tmp, h), limited)
	if err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if n > c.MaxBytes {
		_ = tmp.Close()
		return nil, fmt.Errorf("artifact exceeds max size limit (%d bytes)", c.MaxBytes)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Chmod(0o640); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}

	digest := hex.EncodeToString(h.Sum(nil))
	dest, err := c.ObjectPath(digest)
	if err != nil {
		return nil, err
	}
	if st, statErr := os.Stat(dest); statErr == nil && !st.IsDir() {
		// Content already stored: deduplicate cleanly.
		return &CASPutResult{
			SHA256:       digest,
			SizeBytes:    n,
			StoragePath:  dest,
			Deduplicated: true,
		}, nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return nil, err
	}
	cleanup = false
	return &CASPutResult{
		SHA256:       digest,
		SizeBytes:    n,
		StoragePath:  dest,
		Deduplicated: false,
	}, nil
}

// VerifyFile streams the CAS file at sha256Hex and confirms actual disk bytes match the expected digest.
func (c *CASStore) VerifyFile(sha256Hex string) (int64, error) {
	dest, err := c.ObjectPath(sha256Hex)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(dest)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != strings.ToLower(strings.TrimSpace(sha256Hex)) {
		return n, fmt.Errorf("cas integrity mismatch: expected=%s actual=%s", sha256Hex, actual)
	}
	return n, nil
}

// Open opens a stored CAS object for streaming download.
func (c *CASStore) Open(sha256Hex string) (*os.File, string, error) {
	dest, err := c.ObjectPath(sha256Hex)
	if err != nil {
		return nil, "", err
	}
	f, err := os.Open(dest)
	if err != nil {
		return nil, "", err
	}
	return f, dest, nil
}
