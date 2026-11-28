package oci

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"

	"github.com/kinstall/kinstall/pkg/platform/netguard"
)

// PushRequest describes a zero-CLI native Go OCI image inspect/push job (LiveOps 03.7 & 04.4 Engine 4).
type PushRequest struct {
	TarPath      string
	TargetImage  string
	ExpectedArch string // amd64 | arm64
	Username     string
	Password     string
	InsecureTLS  bool
	DryRun       bool
}

// PushResult returns verified OCI image metadata extracted natively in-process without docker CLI or docker.sock.
type PushResult struct {
	DetectedArch   string
	DetectedOS     string
	ManifestDigest string
	LayerCount     int
	Pushed         bool
}

// InspectAndPushTarball loads an OCI/Docker tarball via google/go-containerregistry, enforces Fail-Closed
// architecture equality (preventing x86/ARM cross-push crashes), and optionally writes to a remote OCI registry.
func InspectAndPushTarball(ctx context.Context, req PushRequest) (PushResult, error) {
	img, err := tarball.ImageFromPath(req.TarPath, nil)
	if err != nil {
		return PushResult{}, fmt.Errorf("解析 OCI/Docker 镜像归档失败: %w", err)
	}
	cfg, err := img.ConfigFile()
	if err != nil {
		return PushResult{}, fmt.Errorf("读取镜像 Config 元数据失败: %w", err)
	}
	digest, err := img.Digest()
	if err != nil {
		return PushResult{}, fmt.Errorf("计算镜像 Manifest Digest 失败: %w", err)
	}
	layers, err := img.Layers()
	if err != nil {
		return PushResult{}, fmt.Errorf("读取镜像层清单失败: %w", err)
	}

	res := PushResult{
		DetectedArch:   cfg.Architecture,
		DetectedOS:     cfg.OS,
		ManifestDigest: digest.String(),
		LayerCount:     len(layers),
	}

	expected := strings.ToLower(strings.TrimSpace(req.ExpectedArch))
	detected := strings.ToLower(strings.TrimSpace(cfg.Architecture))
	if expected != "" && detected != expected {
		return res, fmt.Errorf("镜像 CPU 架构不匹配（Fail-Closed 阻断）: 期望=%s 实际=%s", expected, detected)
	}

	var nameOpts []name.Option
	if req.InsecureTLS {
		nameOpts = append(nameOpts, name.Insecure)
	}
	ref, err := name.ParseReference(strings.TrimSpace(req.TargetImage), nameOpts...)
	if err != nil {
		return res, fmt.Errorf("目标镜像引用格式非法: %w", err)
	}

	if req.DryRun {
		return res, nil
	}

	rt := netguard.NewSafeTransport(nil, true)
	if req.InsecureTLS {
		rt.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true} // #nosec G402 -- explicit opt-in for private lab registries only
	}
	opts := []remote.Option{
		remote.WithContext(ctx),
		remote.WithTransport(rt),
	}
	if strings.TrimSpace(req.Username) != "" {
		opts = append(opts, remote.WithAuth(&authn.Basic{Username: req.Username, Password: req.Password}))
	} else {
		opts = append(opts, remote.WithAuth(authn.Anonymous))
	}
	if err := remote.Write(ref, img, opts...); err != nil {
		return res, fmt.Errorf("推送 OCI 镜像至 %s 失败: %w", ref.Name(), err)
	}
	res.Pushed = true
	return res, nil
}

// Ensure interface compatibility check for custom transports if needed.
var _ http.RoundTripper = (*http.Transport)(nil)
