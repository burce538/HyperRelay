package forwarder

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestUDPSourceAddressKeepsEachIngressAddress(t *testing.T) {
	target := udpEchoTarget(t)
	forwarder, err := NewUDPForwarder(1, 0, target.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	forwarder.EnableSourceAddress()
	lease, err := forwarder.PrepareListener(NewListenerManager(), nil)
	if err != nil {
		t.Fatal(err)
	}
	lease.Activate()
	t.Cleanup(func() { _ = forwarder.Close() })
	port := lease.LocalAddr().(*net.UDPAddr).Port
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	destinations := map[string]net.IP{"on-first-ip": net.IPv4(127, 0, 0, 1), "on-second-ip": net.IPv4(127, 0, 0, 2)}
	for _, label := range []string{"on-first-ip", "on-second-ip"} {
		if _, err := client.WriteToUDP([]byte(label), &net.UDPAddr{IP: destinations[label], Port: port}); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		var buffer [64]byte
		n, from, err := client.ReadFromUDP(buffer[:])
		if err != nil {
			t.Fatal(err)
		}
		payload := string(bytes.TrimSpace(buffer[:n]))
		if !from.IP.Equal(destinations[payload]) || from.Port != port {
			t.Fatalf("reply %q came from %s, expected %s:%d", payload, from, destinations[payload], port)
		}
		delete(destinations, payload)
	}
}
