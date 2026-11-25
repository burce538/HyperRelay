package agent

import (
	"io"
	"math/rand/v2"
	"net"
	"strconv"
	"testing"
	"time"

	"hyperrelay/pkg/protocol"
)

func policyFreePort(t *testing.T) int {
	t.Helper()
	l, u := policyListenerPair(t, "", "")
	port := u.LocalAddr().(*net.UDPAddr).Port
	l.Close()
	u.Close()
	return port
}

func policyListenerPair(t *testing.T, host, family string) (net.Listener, *net.UDPConn) {
	t.Helper()
	// TCP/UDP ephemeral allocators can walk different Windows exclusion or
	// TIME_WAIT ranges. Sample bounded, independent candidates and verify both
	// actual bindings, without changing system reservations or production binds.
	for attempt := 0; attempt < 64; attempt++ {
		port := 20000 + rand.IntN(40000)
		u, e := net.ListenUDP("udp"+family, &net.UDPAddr{IP: net.ParseIP(host), Port: port})
		if e != nil {
			continue
		}
		l, e := net.Listen("tcp"+family, net.JoinHostPort(host, strconv.Itoa(port)))
		if e == nil {
			return l, u
		}
		u.Close()
	}
	t.Fatal("no target port available to both TCP and UDP listeners after 64 candidates")
	return nil, nil
}

func TestUserAdmissionCombinesTCPAndUDPAcrossRules(t *testing.T) {
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcp.Close()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); io.Copy(conn, conn) }()
		}
	}()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	go func() {
		b := make([]byte, 64)
		for {
			n, addr, err := udp.ReadFromUDP(b)
			if err != nil {
				return
			}
			udp.WriteToUDP(b[:n], addr)
		}
	}()
	pm := NewPortManager()
	pm.directDial = (&net.Dialer{}).DialContext
	defer pm.CloseAll()
	limits := protocol.PolicyLimits{ConnectionLimit: 2, IPLimit: 1}
	rules := []protocol.RuleItem{
		{ID: 1, UserID: 7, UserLimits: limits, ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: tcp.Addr().(*net.TCPAddr).Port, Protocol: "tcp"},
		{ID: 2, UserID: 7, UserLimits: limits, ListenPort: policyFreePort(t), TargetHost: "127.0.0.1", TargetPort: udp.LocalAddr().(*net.UDPAddr).Port, Protocol: "udp"},
	}
	for _, result := range pm.SyncRules(rules) {
		if result.State != "running" {
			t.Fatal(result)
		}
	}
	client, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(rules[0].ListenPort)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.SetDeadline(time.Now().Add(time.Second))
	client.Write([]byte("ok"))
	var response [2]byte
	if _, err := io.ReadFull(client, response[:]); err != nil {
		t.Fatal(err)
	}
	packet, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: rules[1].ListenPort})
	if err != nil {
		t.Fatal(err)
	}
	defer packet.Close()
	packet.SetDeadline(time.Now().Add(time.Second))
	packet.Write([]byte("ok"))
	if _, err := packet.Read(response[:]); err != nil {
		t.Fatal(err)
	}
	extra, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(rules[0].ListenPort)), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	extra.SetDeadline(time.Now().Add(time.Second))
	extra.Write([]byte("no"))
	if n, _ := extra.Read(response[:]); n != 0 {
		t.Fatal("third mixed connection exceeded shared user limit")
	}
	if pm.userPolicies[7].policy.ActiveConnections() != 2 {
		t.Fatal("user did not share one admission budget across rules")
	}
	// A changed user cap closes all old consumers before creating the new budget.
	for i := range rules {
		rules[i].UserLimits.ConnectionLimit = 1
	}
	pm.SyncRules(rules)
	client.SetDeadline(time.Now().Add(time.Second))
	if n, _ := client.Read(response[:]); n != 0 {
		t.Fatal("user policy update left an old TCP consumer alive")
	}
	if pm.userPolicies[7].policy.ActiveConnections() != 0 {
		t.Fatal("replaced user budget retained leases")
	}
}
