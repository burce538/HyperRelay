package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"hyperrelay/internal/master/middleware"
	"hyperrelay/pkg/protocol"

	"github.com/sirupsen/logrus"
)

type NodeUpdateStatus struct {
	ID     string `json:"id"`
	NodeID uint   `json:"node_id"`
	State  string `json:"state"`
	SHA256 string `json:"sha256"`
	Error  string `json:"error,omitempty"`
}

type nodeUpdateJob struct {
	NodeUpdateStatus
	owner   uint
	node    *ConnectedNode
	created time.Time
}

func (job *nodeUpdateJob) active() bool { return job.State == "queued" || job.State == "restarting" }

func (m *NodeManager) pruneUpdates(now time.Time) {
	for id, job := range m.updates {
		elapsed := now.Sub(job.created)
		if elapsed >= 30*time.Minute {
			delete(m.updates, id)
		} else if elapsed >= 3*time.Minute && job.active() {
			job.State, job.Error = "failed", "等待节点确认更新超时，请检查节点状态和更新前备份"
		}
	}
}

func (m *NodeManager) QueueNodeUpdates(ctx context.Context, htmlPath string, owner uint, handles []string) ([]NodeUpdateStatus, error) {
	if len(handles) == 0 || len(handles) > 16 {
		return nil, errors.New("请选择 1 至 16 个节点")
	}
	now := time.Now()
	nodes := make([]*ConnectedNode, 0, len(handles))
	releases := make(map[string]string, 2)
	seen := make(map[string]bool, len(handles))
	for _, handle := range handles {
		node, err := m.maintenanceNode(ctx, handle)
		if err != nil {
			return nil, err
		}
		nodeKey := node.InstanceKey()
		if seen[nodeKey] {
			continue
		}
		seen[nodeKey] = true
		cap := node.Maintenance
		if !cap.Update || protocol.NodeReleaseName(cap.Arch) == "" || len(cap.Build) != 64 {
			return nil, fmt.Errorf("节点 #%d 未启用 HTTPS 远程更新", node.ID)
		}
		if releases[cap.Arch] == "" {
			hash, err := publishedNodeDigest(htmlPath, cap.Arch)
			if err != nil {
				return nil, err
			}
			releases[cap.Arch] = hash
		}
		if releases[cap.Arch] == cap.Build {
			return nil, fmt.Errorf("节点 #%d 已运行当前发行包", node.ID)
		}
		nodes = append(nodes, node)
	}
	m.maintenanceMu.Lock()
	defer m.maintenanceMu.Unlock()
	m.pruneUpdates(now)
	if len(m.updates)+len(nodes) > 128 {
		return nil, errors.New("节点更新任务已达上限，请稍后再试")
	}
	for _, job := range m.updates {
		if job.node != nil && seen[job.node.InstanceKey()] && job.active() {
			return nil, fmt.Errorf("节点 #%d 已有进行中的更新", job.NodeID)
		}
	}
	if m.updates == nil {
		m.updates = make(map[string]*nodeUpdateJob)
	}
	results := make([]NodeUpdateStatus, 0, len(nodes))
	for _, node := range nodes {
		id := middleware.GenerateToken()
		job := &nodeUpdateJob{
			NodeUpdateStatus: NodeUpdateStatus{ID: id, NodeID: node.ID, State: "queued", SHA256: releases[node.Maintenance.Arch]},
			owner:            owner, node: node, created: now,
		}
		m.updates[id] = job
		if !sendMaintenance(node, protocol.MsgTypeNodeUpdate, protocol.NodeUpdateRequest{ID: id, SHA256: job.SHA256}) {
			job.State, job.Error = "failed", "节点控制通道不可用，未能下发"
		}
		logrus.WithFields(logrus.Fields{"admin_id": owner, "node_id": node.ID, "update_state": job.State, "release_sha256": job.SHA256}).Info("节点更新")
		results = append(results, job.NodeUpdateStatus)
	}
	return results, nil
}

func (m *NodeManager) GetNodeUpdate(id string, owner uint) (NodeUpdateStatus, bool) {
	m.maintenanceMu.Lock()
	defer m.maintenanceMu.Unlock()
	m.pruneUpdates(time.Now())
	job := m.updates[id]
	if job == nil || job.owner != owner {
		return NodeUpdateStatus{}, false
	}
	return job.NodeUpdateStatus, true
}

func (m *NodeManager) acceptUpdateReport(node *ConnectedNode, report protocol.NodeUpdateReport) {
	m.maintenanceMu.Lock()
	defer m.maintenanceMu.Unlock()
	job := m.updates[report.ID]
	if job == nil || job.node != node || !job.active() {
		return
	}
	switch report.State {
	case "restarting":
		job.State = report.State
	case "failed":
		if len(report.Error) > 512 {
			report.Error = "节点更新失败"
		}
		job.State, job.Error = report.State, report.Error
	}
}

func (m *NodeManager) observeUpdateRestart(node *ConnectedNode) {
	if node.Maintenance.Build == "" || node.BootID == "" {
		return
	}
	m.maintenanceMu.Lock()
	defer m.maintenanceMu.Unlock()
	nodeKey := node.InstanceKey()
	for _, job := range m.updates {
		if job.active() && job.node != nil && job.node.InstanceKey() == nodeKey && job.node.BootID != node.BootID && job.SHA256 == node.Maintenance.Build {
			job.State, job.Error = "succeeded", ""
			logrus.WithFields(logrus.Fields{"admin_id": job.owner, "node_id": node.ID, "release_sha256": job.SHA256}).Info("节点已重新上线并确认更新")
		}
	}
}

func publishedNodeDigest(htmlPath, arch string) (string, error) {
	filename := filepath.Join(htmlPath, "download", protocol.NodeReleaseName(arch))
	sig, err := os.Stat(filename + ".sig")
	if err != nil || !sig.Mode().IsRegular() || sig.Size() <= 0 || sig.Size() > 16<<10 {
		return "", errors.New("主控尚未发布对应架构的节点签名")
	}
	binary, err := os.Open(filename)
	if err != nil {
		return "", errors.New("主控尚未发布对应架构的节点程序")
	}
	defer binary.Close()
	info, err := binary.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > protocol.MaxNodeRelease {
		return "", errors.New("已发布节点程序大小无效")
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(binary, protocol.MaxNodeRelease+1))
	if err != nil || n != info.Size() {
		return "", errors.New("无法读取完整的已发布节点程序")
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
