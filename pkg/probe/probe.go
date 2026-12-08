package probe

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"hyperrelay/pkg/protocol"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/load"
	"github.com/shirou/gopsutil/v3/mem"
	psnet "github.com/shirou/gopsutil/v3/net"
	"github.com/shirou/gopsutil/v3/process"
)

type Probe struct {
	mu            sync.Mutex
	lastTime      time.Time
	lastTotalUp   uint64
	lastTotalDown uint64
	hostOnce      sync.Once
	hostInfo      protocol.ProbeHostMetrics
}

var defaultProbe = &Probe{
	lastTime: time.Now(),
}

func (p *Probe) collectHost() *protocol.ProbeHostMetrics {
	p.hostOnce.Do(func() {
		p.hostInfo.Platform = runtime.GOOS
		p.hostInfo.Arch = runtime.GOARCH
		if name, _, version, err := host.PlatformInformation(); err == nil && name != "" {
			p.hostInfo.Platform, p.hostInfo.PlatformVersion = name, version
		}
		if cpus, err := cpu.Info(); err == nil {
			seen := make(map[string]bool)
			for _, info := range cpus {
				if info.ModelName != "" && !seen[info.ModelName] {
					seen[info.ModelName] = true
					p.hostInfo.CPUModels = append(p.hostInfo.CPUModels, info.ModelName)
				}
			}
		}
	})
	metrics := p.hostInfo
	root := string(os.PathSeparator)
	if runtime.GOOS == "windows" {
		if dir, err := os.Getwd(); err == nil {
			root = filepath.VolumeName(dir) + root
		}
	}
	if d, err := disk.Usage(root); err == nil {
		metrics.DiskTotal, metrics.DiskUsed = &d.Total, &d.Used
	}
	if s, err := mem.SwapMemory(); err == nil {
		metrics.SwapTotal, metrics.SwapUsed = &s.Total, &s.Used
	}
	if avg, err := load.Avg(); err == nil {
		metrics.Load1, metrics.Load5, metrics.Load15 = &avg.Load1, &avg.Load5, &avg.Load15
	}
	if pids, err := process.Pids(); err == nil {
		count := len(pids)
		metrics.ProcessCount = &count
	}
	metrics.TCPConnCount, metrics.UDPConnCount = collectSocketCounts()
	return &metrics
}

// CollectMetrics 采集当前系统的各项硬件资源与流量统计
func CollectMetrics() protocol.SystemMetrics {
	defaultProbe.mu.Lock()
	defer defaultProbe.mu.Unlock()

	var metrics protocol.SystemMetrics

	// 1. CPU
	cpuPercents, err := cpu.Percent(0, false)
	if err == nil && len(cpuPercents) > 0 {
		metrics.CPUPercent = cpuPercents[0]
	}

	// 2. Memory
	vMem, err := mem.VirtualMemory()
	if err == nil {
		metrics.MemPercent = vMem.UsedPercent
		metrics.MemTotal = vMem.Total
		metrics.MemUsed = vMem.Used
	}

	// 3. Uptime
	uptime, err := host.Uptime()
	if err == nil {
		metrics.Uptime = uptime
	}

	// 4. Network IO
	ioCounters, err := psnet.IOCounters(false)
	if err == nil && len(ioCounters) > 0 {
		var totalBytesSent uint64
		var totalBytesRecv uint64
		for _, io := range ioCounters {
			totalBytesSent += io.BytesSent
			totalBytesRecv += io.BytesRecv
		}

		now := time.Now()
		elapsed := now.Sub(defaultProbe.lastTime).Seconds()

		if elapsed > 0 && defaultProbe.lastTotalUp > 0 {
			if totalBytesSent >= defaultProbe.lastTotalUp {
				metrics.NetUpSpeed = uint64(float64(totalBytesSent-defaultProbe.lastTotalUp) / elapsed)
			}
			if totalBytesRecv >= defaultProbe.lastTotalDown {
				metrics.NetDownSpeed = uint64(float64(totalBytesRecv-defaultProbe.lastTotalDown) / elapsed)
			}
		}

		metrics.NetTotalUp = totalBytesSent
		metrics.NetTotalDown = totalBytesRecv

		defaultProbe.lastTime = now
		defaultProbe.lastTotalUp = totalBytesSent
		defaultProbe.lastTotalDown = totalBytesRecv
	}

	metrics.Host = defaultProbe.collectHost()
	return metrics
}
