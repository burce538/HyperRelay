package agent

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"debug/elf"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"hyperrelay/pkg/protocol"

	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

func maintenanceCapabilities(cfg NodeConfig) *protocol.NodeMaintenance {
	server, err := url.Parse(cfg.MasterURL)
	if err != nil || server.Scheme != "https" || runtime.GOOS != "linux" || (!cfg.RemoteTerminal && !cfg.RemoteUpdate) {
		return nil
	}
	cap := &protocol.NodeMaintenance{Terminal: cfg.RemoteTerminal}
	if cfg.RemoteUpdate && protocol.NodeReleaseName(runtime.GOARCH) != "" && os.Getenv("INVOCATION_ID") != "" {
		if exe, err := os.Open("/proc/self/exe"); err == nil {
			defer exe.Close()
			digest := sha256.New()
			n, err := io.Copy(digest, io.LimitReader(exe, protocol.MaxNodeRelease+1))
			if err == nil && n > 0 && n <= protocol.MaxNodeRelease {
				cap.Update, cap.Arch, cap.Build = true, runtime.GOARCH, hex.EncodeToString(digest.Sum(nil))
			}
		}
	}
	return cap
}

func (a *Agent) startNodeUpdate(ctx context.Context, conn *websocket.Conn, job protocol.NodeUpdateRequest) {
	if !a.updateMu.TryLock() {
		_ = a.sendControl(conn, protocol.MsgTypeUpdateReport, protocol.NodeUpdateReport{ID: job.ID, State: "failed", Error: "节点正在更新"})
		return
	}
	go func() {
		defer a.updateMu.Unlock()
		a.runNodeUpdate(ctx, conn, job)
	}()
}

func (a *Agent) runNodeUpdate(ctx context.Context, conn *websocket.Conn, job protocol.NodeUpdateRequest) {
	fail := func(err error) {
		_ = a.sendControl(conn, protocol.MsgTypeUpdateReport, protocol.NodeUpdateReport{ID: job.ID, State: "failed", Error: err.Error()})
	}
	if a.maintenance == nil || !a.maintenance.Update {
		fail(errors.New("节点未启用受系统服务管理的远程更新"))
		return
	}
	select {
	case <-a.restart:
		return
	default:
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err != nil {
		fail(errors.New("无法确定当前节点程序路径"))
		return
	}
	err = installNodeRelease(ctx, a.cfg.MasterURL, a.cfg.ReleasePublicKey, executable, a.maintenance.Arch, job.SHA256)
	if err != nil {
		fail(err)
		return
	}
	if err := a.sendControl(conn, protocol.MsgTypeUpdateReport, protocol.NodeUpdateReport{ID: job.ID, State: "restarting"}); err != nil {
		if err := os.Rename(executable+".previous", executable); err != nil {
			logrus.Error("更新确认未送达且恢复旧二进制失败，请检查备份")
		}
		return
	}
	close(a.restart)
}

func installNodeRelease(ctx context.Context, master, keyPath, executable, arch, expected string) error {
	decoded, err := hex.DecodeString(expected)
	release := protocol.NodeReleaseName(arch)
	if err != nil || len(decoded) != sha256.Size || release == "" {
		return errors.New("更新摘要或节点架构无效")
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return errors.New("无法读取节点发布签名公钥")
	}
	endpoint, err := url.Parse(master)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return errors.New("节点更新需要受信任的 HTTPS 主控")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	signature, err := fetchRelease(ctx, client, endpoint.JoinPath("download", release+".sig").String(), 16<<10)
	if err != nil {
		return fmt.Errorf("下载签名失败: %w", err)
	}
	defer signature.Close()
	signatureBytes, err := io.ReadAll(signature)
	if err != nil {
		return errors.New("无法读取更新签名")
	}
	binary, err := fetchRelease(ctx, client, endpoint.JoinPath("download", release).String(), protocol.MaxNodeRelease)
	if err != nil {
		return fmt.Errorf("下载节点程序失败: %w", err)
	}
	defer binary.Close()

	current, err := os.Stat(executable)
	if err != nil || !current.Mode().IsRegular() {
		return errors.New("当前节点程序无法替换")
	}
	staged, err := os.CreateTemp(filepath.Dir(executable), ".hyperrelay-update-*")
	if err != nil {
		return errors.New("节点程序目录不可写")
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(staged, digest), binary)
	if err != nil || n == 0 || n > protocol.MaxNodeRelease {
		return errors.New("节点程序下载不完整或大小超限")
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected || !verifyRelease(keyPEM, digest.Sum(nil), signatureBytes) {
		return errors.New("节点程序摘要或签名校验失败")
	}
	image, err := elf.NewFile(staged)
	if err != nil || (arch == "amd64" && image.Machine != elf.EM_X86_64) || (arch == "arm64" && image.Machine != elf.EM_AARCH64) {
		return errors.New("签名包与节点架构不匹配")
	}
	if err := staged.Chmod(current.Mode().Perm()); err != nil {
		return errors.New("无法设置节点程序权限")
	}
	if err := staged.Sync(); err != nil {
		return errors.New("无法持久化节点程序")
	}
	if err := staged.Close(); err != nil {
		return errors.New("无法完成节点程序写入")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	prior := staged.Name() + ".previous"
	defer os.Remove(prior)
	if err := os.Link(executable, prior); err != nil {
		return errors.New("无法保留更新前的节点程序")
	}
	if err := os.Rename(prior, executable+".previous"); err != nil {
		return errors.New("无法提交节点备份")
	}
	if err := os.Rename(staged.Name(), executable); err != nil {
		return errors.New("无法替换节点程序")
	}
	return nil
}

func fetchRelease(ctx context.Context, client *http.Client, address string, limit int64) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接发布端点")
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		resp.Body.Close()
		return nil, fmt.Errorf("发布端点 HTTP %d 或文件过大", resp.StatusCode)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, limit+1), resp.Body}, nil
}

func verifyRelease(keyPEM, digest, signature []byte) bool {
	block, _ := pem.Decode(keyPEM)
	if block == nil || len(signature) > 16<<10 {
		return false
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil && block.Type == "RSA PUBLIC KEY" {
		key, err = x509.ParsePKCS1PublicKey(block.Bytes)
	}
	if err != nil {
		return false
	}
	switch k := key.(type) {
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(k, crypto.SHA256, digest, signature) == nil
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(k, digest, signature)
	}
	return false
}
