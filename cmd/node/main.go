package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"hyperrelay/internal/node/agent"
	"hyperrelay/pkg/forwarder"
	"hyperrelay/pkg/resource"
	"hyperrelay/pkg/tunnel"

	"github.com/sirupsen/logrus"
)

type parsedNodeCLI struct {
	versionOnly    bool
	usageOnly      bool
	version        string
	rustQUICBinary string
	cfg            agent.NodeConfig
}

func parseNodeCLI(args []string, getenv func(string) string) (parsedNodeCLI, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	envOr := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}

	fs := flag.NewFlagSet("node", flag.ContinueOnError)
	token := fs.String("t", "", "Node Authentication Token (UUID)")
	masterURL := fs.String("u", "", "Master Panel URL")
	wsPort := fs.Int("ws-port", 0, "Custom tunnel listen port (e.g. 28888)")
	publicAddr := fs.String("public-addr", getenv("HYPERRELAY_PUBLIC_ADDR"), "Advertised external/NAT tunnel address for outbound nodes (e.g. nat.example.com:45678 or :45678)")
	tunnelType := fs.String("tunnel-type", "quic", "Inter-node tunnel type: quic | smux")
	isOutbound := fs.Bool("o", false, "Is Outbound Node (落地端)")
	versionFlag := fs.Bool("version", false, "Print version")
	stateDir := fs.String("state-dir", getenv("HYPERRELAY_STATE_DIR"), "Persistent traffic state directory (absolute; default OS application state directory)")
	trustPrivateNetwork := fs.Bool("trust-private-network", getenv("HYPERRELAY_TRUST_PRIVATE_NETWORK") == "1" || getenv("NYANPASS_TRUST_PRIVATE_NETWORK") == "1", "Explicitly trust private network for plaintext control and HTTP/WS tunnels")
	allowTargets := fs.String("allow-targets", getenv("HYPERRELAY_ALLOW_TARGETS"), "Private destination exceptions: comma-separated CIDR or CIDR@port")
	blockTargets := fs.String("block-targets", getenv("HYPERRELAY_BLOCK_TARGETS"), "Additional blocked destination CIDRs, including management networks")
	poolSizeFlag := fs.String("pool-size", envOr("HYPERRELAY_TUNNEL_POOL_SIZE", "4"), "Tunnel pool slots (1..16; default 4)")
	tlsSmuxV2 := fs.Bool("tls-smux-v2", envOr("HYPERRELAY_TLS_SMUX_V2", "1") == "1", "Negotiate SMUX v2 on TLS tunnels when the peer supports it")
	udpMode := fs.String("quic-udp-mode", envOr("HYPERRELAY_QUIC_UDP_MODE", "auto"), "QUIC UDP mode: auto or stream (controlled experiments)")
	rustQUICBinary := fs.String("rust-quic-binary", getenv("NYANPASS_RUST_QUIC_BINARY"), "Use a Rust QUIC worker for this node (Linux)")
	noPrewarm := fs.Bool("no-prewarm", getenv("HYPERRELAY_NO_PREWARM") == "1", "Disable physical pool prewarming (controlled cold-start experiments)")
	tcpWorkLimit := fs.String("process-tcp-limit", envOr("HYPERRELAY_PROCESS_TCP_LIMIT", strconv.FormatInt(resource.DefaultTCPWorkLimit, 10)), "Process TCP forwarding/authorized-target work slots (positive; default 16384)")
	processPending := fs.String("process-pending-limit", envOr("HYPERRELAY_PROCESS_PENDING_LIMIT", strconv.FormatInt(resource.DefaultProcessPendingLimit, 10)), "Process business establishment slots (positive; default 1024)")
	peerPending := fs.String("peer-pending-limit", envOr("HYPERRELAY_PEER_PENDING_LIMIT", strconv.FormatInt(resource.DefaultPeerPendingLimit, 10)), "Business establishment slots per route/authenticated peer (positive; default 128)")
	userUDPBuffers := fs.String("user-udp-buffer-bytes", envOr("HYPERRELAY_USER_UDP_BUFFER_BYTES", strconv.FormatInt(forwarder.DefaultUserUDPBufferBytes, 10)), "Shared UDP application packet bytes per user on this Node (positive; default 67108864)")
	inboundTransports := fs.String("inbound-transport-limit", envOr("HYPERRELAY_INBOUND_TRANSPORT_LIMIT", strconv.FormatInt(resource.DefaultInboundTransportLimit, 10)), "Process incoming tunnel transport owners including handshakes (positive; default 1024)")
	inboundAuth := fs.String("inbound-auth-limit", envOr("HYPERRELAY_INBOUND_AUTH_LIMIT", strconv.FormatInt(resource.DefaultInboundAuthLimit, 10)), "Process incoming tunnel establishment handlers (positive; default 1024)")
	authorizedUDP := fs.String("authorized-udp-limit", envOr("HYPERRELAY_AUTHORIZED_UDP_LIMIT", strconv.FormatInt(resource.DefaultAuthorizedUDPLimit, 10)), "Process authorized UDP target work slots (positive; default 4096)")
	outboundSlots := fs.String("outbound-slot-limit", envOr("HYPERRELAY_OUTBOUND_SLOT_LIMIT", strconv.FormatInt(resource.DefaultOutboundSlots, 10)), "Process reserved outbound pool slots (positive; default 1024)")
	peerOutboundSlots := fs.String("peer-outbound-slot-limit", envOr("HYPERRELAY_PEER_OUTBOUND_SLOT_LIMIT", strconv.FormatInt(resource.DefaultPeerOutboundSlots, 10)), "Reserved outbound pool slots per endpoint (positive; default 64)")
	listenerLimitFlag := fs.String("listener-limit", envOr("HYPERRELAY_LISTENER_LIMIT", strconv.FormatInt(resource.DefaultListenerLimit, 10)), "Process forwarding physical listener owners (positive; default 1024)")

	if err := fs.Parse(args); err != nil {
		return parsedNodeCLI{}, err
	}

	const version = "nc20260412-open"
	if *versionFlag {
		return parsedNodeCLI{versionOnly: true, version: version}, nil
	}
	if *token == "" && *masterURL == "" && len(args) == 0 {
		return parsedNodeCLI{usageOnly: true, version: version}, nil
	}
	if *token == "" || *masterURL == "" {
		return parsedNodeCLI{}, fmt.Errorf("缺少必需参数: -t <Token> 和 -u <MasterURL>")
	}

	tcpLimit, err := resource.ParseTCPWorkLimit(*tcpWorkLimit)
	if err != nil {
		return parsedNodeCLI{}, err
	}
	if err := resource.ConfigureProcessTCP(tcpLimit); err != nil {
		return parsedNodeCLI{}, err
	}
	pendingLimit, err := resource.ParsePendingLimit(*processPending, "process-pending-limit")
	if err != nil {
		return parsedNodeCLI{}, err
	}
	peerLimit, err := resource.ParsePendingLimit(*peerPending, "peer-pending-limit")
	if err != nil {
		return parsedNodeCLI{}, err
	}
	if err := resource.ConfigureProcessPending(pendingLimit, peerLimit); err != nil {
		return parsedNodeCLI{}, err
	}
	userUDPBytes, err := strconv.ParseInt(*userUDPBuffers, 10, 64)
	if err != nil || userUDPBytes <= 0 {
		return parsedNodeCLI{}, fmt.Errorf("user-udp-buffer-bytes must be a positive integer")
	}
	inboundLimit, err := resource.ParseInboundLimit(*inboundTransports, "inbound-transport-limit")
	if err != nil {
		return parsedNodeCLI{}, err
	}
	authLimit, err := resource.ParseInboundLimit(*inboundAuth, "inbound-auth-limit")
	if err != nil {
		return parsedNodeCLI{}, err
	}
	if err := resource.ConfigureProcessInbound(inboundLimit, authLimit); err != nil {
		return parsedNodeCLI{}, err
	}
	udpLimit, err := resource.ParseAuthorizedUDPLimit(*authorizedUDP)
	if err != nil {
		return parsedNodeCLI{}, err
	}
	if err := resource.ConfigureAuthorizedUDP(udpLimit); err != nil {
		return parsedNodeCLI{}, err
	}
	outboundLimit, err := resource.ParseOutboundLimit(*outboundSlots, "outbound-slot-limit")
	if err != nil {
		return parsedNodeCLI{}, err
	}
	peerOutboundLimit, err := resource.ParseOutboundLimit(*peerOutboundSlots, "peer-outbound-slot-limit")
	if err != nil {
		return parsedNodeCLI{}, err
	}
	if err := resource.ConfigureOutbound(outboundLimit, peerOutboundLimit); err != nil {
		return parsedNodeCLI{}, err
	}
	listenerLimit, err := resource.ParseListenerLimit(*listenerLimitFlag)
	if err != nil {
		return parsedNodeCLI{}, err
	}
	if err := resource.ConfigureListeners(listenerLimit); err != nil {
		return parsedNodeCLI{}, err
	}

	poolSize, err := strconv.Atoi(*poolSizeFlag)
	if err != nil || poolSize < 1 || poolSize > 16 {
		return parsedNodeCLI{}, fmt.Errorf("pool-size must be an integer from 1 to 16")
	}
	if *udpMode != "auto" && *udpMode != "stream" {
		return parsedNodeCLI{}, fmt.Errorf("quic-udp-mode must be auto or stream")
	}
	destinationPolicy, err := forwarder.NewDestinationPolicy(*allowTargets, *blockTargets)
	if err != nil {
		return parsedNodeCLI{}, err
	}
	cleanPublicAddr := strings.TrimSpace(*publicAddr)
	if cleanPublicAddr != "" {
		if len(cleanPublicAddr) > 265 || strings.ContainsAny(cleanPublicAddr, "/\\ @\t\r\n") {
			return parsedNodeCLI{}, fmt.Errorf("public-addr format invalid: %s", cleanPublicAddr)
		}
		if strings.HasPrefix(cleanPublicAddr, ":") {
			p, err := strconv.Atoi(strings.TrimPrefix(cleanPublicAddr, ":"))
			if err != nil || p < 1 || p > 65535 {
				return parsedNodeCLI{}, fmt.Errorf("public-addr port invalid: %s", cleanPublicAddr)
			}
			cleanPublicAddr = ":" + strconv.Itoa(p)
		} else {
			h, ps, err := net.SplitHostPort(cleanPublicAddr)
			p, pErr := strconv.Atoi(ps)
			if err != nil || h == "" || pErr != nil || p < 1 || p > 65535 {
				return parsedNodeCLI{}, fmt.Errorf("public-addr must be host:port or :port: %s", cleanPublicAddr)
			}
			cleanPublicAddr = net.JoinHostPort(h, strconv.Itoa(p))
		}
	}
	cfg := agent.NodeConfig{
		RemoteTerminal:      getenv("HYPERRELAY_REMOTE_TERMINAL") == "1",
		RemoteUpdate:        getenv("HYPERRELAY_REMOTE_UPDATE") == "1",
		ReleasePublicKey:    envOr("HYPERRELAY_RELEASE_PUBLIC_KEY", "/etc/hyperrelay/release-signing.pub"),
		UserUDPBufferBytes:  userUDPBytes,
		PoolSize:            poolSize,
		ForceUDPStream:      *udpMode == "stream",
		DisablePrewarm:      *noPrewarm,
		TLSSmuxV2:           *tlsSmuxV2,
		TrustPrivateNetwork: *trustPrivateNetwork,
		DestinationPolicy:   destinationPolicy,
		StateDir:            *stateDir,
		Token:               *token,
		MasterURL:           *masterURL,
		WSPort:              *wsPort,
		PublicAddr:          cleanPublicAddr,
		TunnelType:          *tunnelType,
		IsOutbound:          *isOutbound,
		Version:             version,
	}
	if *isOutbound && cfg.WSPort <= 0 && *stateDir != "" {
		cfg.WSPort = 28888
	}
	return parsedNodeCLI{
		version:        version,
		rustQUICBinary: *rustQUICBinary,
		cfg:            cfg,
	}, nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "traffic-migrate" {
		if e := runTrafficMigration(os.Args[2:], os.Stdout); e != nil {
			fmt.Fprintln(os.Stderr, "Traffic migration failed:", e)
			os.Exit(1)
		}
		return
	}
	parsed, err := parseNodeCLI(os.Args[1:], os.Getenv)
	if err != nil {
		logrus.Fatal(err)
	}
	fmt.Printf("Version: %s\n", parsed.version)
	if parsed.versionOnly {
		return
	}
	if parsed.usageOnly {
		fmt.Println("使用方法: ./node -t <Token> -u <MasterURL> [-o] [-ws-port <Port>] [-tunnel-type quic|smux]")
		return
	}
	var worker *tunnel.RustQUIC
	var workerDone <-chan struct{}
	if parsed.rustQUICBinary != "" {
		worker, err = tunnel.StartRustQUIC(parsed.rustQUICBinary)
		if err != nil {
			logrus.Fatal(err)
		}
		defer worker.Close()
		workerDone = worker.Done()
		logrus.Info("QUIC backend: rust")
	}
	cfg := parsed.cfg
	cfg.RustQUIC = worker

	nodeAgent := agent.NewAgent(cfg)
	done := make(chan struct{})
	go func() { nodeAgent.Start(); close(done) }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	select {
	case <-nodeAgent.RestartRequested():
		nodeAgent.Stop()
		if worker != nil {
			worker.Close()
		}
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
