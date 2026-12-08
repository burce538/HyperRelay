//go:build !linux

package probe

func collectSocketCounts() (tcp, udp *uint64) { return nil, nil }
