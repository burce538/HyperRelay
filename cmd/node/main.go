package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"hyperrelay/internal/node/agent"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/resource"
	"hyperrelay/pkg/tunnel"

	"github.com/sirupsen/logrus"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "traffic-migrate" {
		if e := runTrafficMigration(os.Args[2:], os.Stdout); e != nil {
			fmt.Fprintln(os.Stderr, "Traffic migration failed:", e)
			os.Exit(1)
		}
		return
	}
	token := flag.String("t", "", "Node Authentication Token (UUID)")
	masterURL := flag.String("u", "", "Master Panel URL")
	wsPort := flag.Int("ws-port", 0, "Custom tunnel listen port (e.g. 28888)")
	tunnelType := flag.String("tunnel-type", "quic", "Inter-node tunnel type: quic | smux")
	isOutbound := flag.Bool("o", false, "Is Outbound Node (落地端)")
	versionFlag := flag.Bool("version", false, "Print version")
	stateDir := flag.String("state-dir", os.Getenv("HYPERRELAY_STATE_DIR"), "Persistent traffic state directory (absolute; default OS application state directory)")
	trustPrivateNetwork := flag.Bool("trust-private-network", os.Getenv("HYPERRELAY_TRUST_PRIVATE_NETWORK") == "1" || os.Getenv("NYANPASS_TRUST_PRIVATE_NETWORK") == "1", "Explicitly trust private network for plaintext control and HTTP/WS tunnels")
	allowTargets := flag.String("allow-targets", os.Getenv("HYPERRELAY_ALLOW_TARGETS"), "Private destination exceptions: comma-separated CIDR or CIDR@port")
	blockTargets := flag.String("block-targets", os.Getenv("HYPERRELAY_BLOCK_TARGETS"), "Additional blocked destination CIDRs, including management networks")
	poolSizeFlag := flag.String("pool-size", envDefault("HYPERRELAY_TUNNEL_POOL_SIZE", "4"), "Tunnel pool slots (1..16; default 4)")
	tlsSmuxV2 := flag.Bool("tls-smux-v2", envDefault("HYPERRELAY_TLS_SMUX_V2", "1") == "1", "Negotiate SMUX v2 on TLS tunnels when the peer supports it")
	udpMode := flag.String("quic-udp-mode", envDefault("HYPERRELAY_QUIC_UDP_MODE", "auto"), "QUIC UDP mode: auto or stream (controlled experiments)")
	rustQUICBinary := flag.String("rust-quic-binary", os.Getenv("NYANPASS_RUST_QUIC_BINARY"), "Use a Rust QUIC worker for this node (Linux)")
	noPrewarm := flag.Bool("no-prewarm", os.Getenv("HYPERRELAY_NO_PREWARM") == "1", "Disable physical pool prewarming (controlled cold-start experiments)")
	tcpWorkLimit := flag.String("process-tcp-limit", envDefault("HYPERRELAY_PROCESS_TCP_LIMIT", strconv.FormatInt(resource.DefaultTCPWorkLimit, 10)), "Process TCP forwarding/authorized-target work slots (positive; default 16384)")
	processPending := flag.String("process-pending-limit", envDefault("HYPERRELAY_PROCESS_PENDING_LIMIT", strconv.FormatInt(resource.DefaultProcessPendingLimit, 10)), "Process business establishment slots (positive; default 1024)")
	peerPending := flag.String("peer-pending-limit", envDefault("HYPERRELAY_PEER_PENDING_LIMIT", strconv.FormatInt(resource.DefaultPeerPendingLimit, 10)), "Business establishment slots per route/authenticated peer (positive; default 128)")
	userUDPBuffers := flag.String("user-udp-buffer-bytes", envDefault("HYPERRELAY_USER_UDP_BUFFER_BYTES", strconv.FormatInt(forwarder.DefaultUserUDPBufferBytes, 10)), "Shared UDP application packet bytes per user on this Node (positive; default 67108864)")
	inboundTransports := flag.String("inbound-transport-limit", envDefault("HYPERRELAY_INBOUND_TRANSPORT_LIMIT", strconv.FormatInt(resource.DefaultInboundTransportLimit, 10)), "Process incoming tunnel transport owners including handshakes (positive; default 1024)")
	inboundAuth := flag.String("inbound-auth-limit", envDefault("HYPERRELAY_INBOUND_AUTH_LIMIT", strconv.FormatInt(resource.DefaultInboundAuthLimit, 10)), "Process incoming tunnel establishment handlers (positive; default 1024)")
	authorizedUDP := flag.String("authorized-udp-limit", envDefault("HYPERRELAY_AUTHORIZED_UDP_LIMIT", strconv.FormatInt(resource.DefaultAuthorizedUDPLimit, 10)), "Process authorized UDP target work slots (positive; default 4096)")
	outboundSlots := flag.String("outbound-slot-limit", envDefault("HYPERRELAY_OUTBOUND_SLOT_LIMIT", strconv.FormatInt(resource.DefaultOutboundSlots, 10)), "Process reserved outbound pool slots (positive; default 1024)")
	peerOutboundSlots := flag.String("peer-outbound-slot-limit", envDefault("HYPERRELAY_PEER_OUTBOUND_SLOT_LIMIT", strconv.FormatInt(resource.DefaultPeerOutboundSlots, 10)), "Reserved outbound pool slots per endpoint (positive; default 64)")
	listenerLimitFlag := flag.String("listener-limit", envDefault("HYPERRELAY_LISTENER_LIMIT", strconv.FormatInt(resource.DefaultListenerLimit, 10)), "Process forwarding physical listener owners (positive; default 1024)")
	flag.Parse()

	version := "nc20260412-open"
	if *versionFlag {
		fmt.Printf("Version: %s\n", version)
		return
	}

	fmt.Printf("Version: %s\n", version)

	if *token == "" && *masterURL == "" && len(os.Args) <= 1 {
		fmt.Println("使用方法: ./node -t <Token> -u <MasterURL> [-o] [-ws-port <Port>] [-tunnel-type quic|smux]")
		return
	}

	if *token == "" || *masterURL == "" {
		logrus.Fatal("缺少必需参数: -t <Token> 和 -u <MasterURL>")
	}
	tcpLimit, err := resource.ParseTCPWorkLimit(*tcpWorkLimit)
	if err != nil {
		logrus.Fatal(err)
	}
	if err := resource.ConfigureProcessTCP(tcpLimit); err != nil {
		logrus.Fatal(err)
	}
	logrus.Infof("Process TCP work admission limit: %d", tcpLimit)
	pendingLimit, err := resource.ParsePendingLimit(*processPending, "process-pending-limit")
	if err != nil {
		logrus.Fatal(err)
	}
	peerLimit, err := resource.ParsePendingLimit(*peerPending, "peer-pending-limit")
	if err != nil {
		logrus.Fatal(err)
	}
	if err := resource.ConfigureProcessPending(pendingLimit, peerLimit); err != nil {
		logrus.Fatal(err)
	}
	logrus.Infof("Business pending admission limits: process=%d peer=%d rule=%d", pendingLimit, peerLimit, resource.DefaultRulePendingLimit)
	userUDPBytes, err := strconv.ParseInt(*userUDPBuffers, 10, 64)
	if err != nil || userUDPBytes <= 0 {
		logrus.Fatal("user-udp-buffer-bytes must be a positive integer")
	}
	logrus.Infof("User UDP application buffer admission limit: %d bytes", userUDPBytes)
	inboundLimit, err := resource.ParseInboundLimit(*inboundTransports, "inbound-transport-limit")
	if err != nil {
		logrus.Fatal(err)
	}
	authLimit, err := resource.ParseInboundLimit(*inboundAuth, "inbound-auth-limit")
	if err != nil {
		logrus.Fatal(err)
	}
	if err := resource.ConfigureProcessInbound(inboundLimit, authLimit); err != nil {
		logrus.Fatal(err)
	}
	logrus.Infof("Incoming tunnel admission limits: transports=%d authorizing=%d connection_authorizing=%d", inboundLimit, authLimit, resource.DefaultConnectionAuthLimit)
	udpLimit, err := resource.ParseAuthorizedUDPLimit(*authorizedUDP)
	if err != nil {
		logrus.Fatal(err)
	}
	if err := resource.ConfigureAuthorizedUDP(udpLimit); err != nil {
		logrus.Fatal(err)
	}
	logrus.Infof("Authorized UDP work admission limit: %d", udpLimit)
	outboundLimit, err := resource.ParseOutboundLimit(*outboundSlots, "outbound-slot-limit")
	if err != nil {
		logrus.Fatal(err)
	}
	peerOutboundLimit, err := resource.ParseOutboundLimit(*peerOutboundSlots, "peer-outbound-slot-limit")
	if err != nil {
		logrus.Fatal(err)
	}
	if err := resource.ConfigureOutbound(outboundLimit, peerOutboundLimit); err != nil {
		logrus.Fatal(err)
	}
	logrus.Infof("Outbound reserved slot limits: process=%d endpoint=%d", outboundLimit, peerOutboundLimit)
	listenerLimit, err := resource.ParseListenerLimit(*listenerLimitFlag)
	if err != nil {
		logrus.Fatal(err)
	}
	if err := resource.ConfigureListeners(listenerLimit); err != nil {
		logrus.Fatal(err)
	}
	logrus.Infof("Forwarding listener admission limit: %d", listenerLimit)

	poolSize, err := strconv.Atoi(*poolSizeFlag)
	if err != nil || poolSize < 1 || poolSize > 16 {
		logrus.Fatal("pool-size must be an integer from 1 to 16")
	}
	if *udpMode != "auto" && *udpMode != "stream" {
		logrus.Fatal("quic-udp-mode must be auto or stream")
	}
	destinationPolicy, err := forwarder.NewDestinationPolicy(*allowTargets, *blockTargets)
	if err != nil {
		logrus.Fatal(err)
	}
	var worker *tunnel.RustQUIC
	var workerDone <-chan struct{}
	if *rustQUICBinary != "" {
		worker, err = tunnel.StartRustQUIC(*rustQUICBinary)
		if err != nil {
			logrus.Fatal(err)
		}
		defer worker.Close()
		workerDone = worker.Done()
		logrus.Info("QUIC backend: rust")
	}
	cfg := agent.NodeConfig{
		UserUDPBufferBytes: userUDPBytes,
		PoolSize:           poolSize, ForceUDPStream: *udpMode == "stream", DisablePrewarm: *noPrewarm,
		TLSSmuxV2:           *tlsSmuxV2,
		TrustPrivateNetwork: *trustPrivateNetwork,
		DestinationPolicy:   destinationPolicy,
		StateDir:            *stateDir,
		Token:               *token,
		MasterURL:           *masterURL,
		WSPort:              *wsPort,
		TunnelType:          *tunnelType,
		IsOutbound:          *isOutbound,
		Version:             version,
		RustQUIC:            worker,
	}

	nodeAgent := agent.NewAgent(cfg)
	done := make(chan struct{})
	go func() { nodeAgent.Start(); close(done) }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	select {
	case <-signals:
		nodeAgent.Stop()
	case <-workerDone:
		nodeAgent.Stop()
		worker.Close()
		logrus.Fatal("Rust QUIC worker exited")
	case <-done:
		if worker != nil {
			worker.Close()
		}
		logrus.Fatal("节点已停止")
	}
}

func envDefault(key, value string) string {
	if s := os.Getenv(key); s != "" {
		return s
	}
	return value
}
