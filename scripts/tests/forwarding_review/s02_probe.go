//go:build ignore

package main

import (
	"context"
	"encoding/json"
	"github.com/sirupsen/logrus"
	"io"
	"hyperrelay/pkg/tunnel"
	"os"
	"time"
)

type probe struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Peer     string `json:"peer"`
	Scope    uint   `json:"scope"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	UDP      bool   `json:"udp"`
}

func main() {
	logrus.SetOutput(io.Discard)
	var cases []probe
	if json.NewDecoder(os.Stdin).Decode(&cases) != nil {
		os.Exit(2)
	}
	results := make([]map[string]interface{}, 0, len(cases))
	identity := tunnel.NewIdentity()
	for _, p := range cases {
		client, e := tunnel.NewClient(p.Protocol, p.Address, 1, &tunnel.ClientSecurity{Identity: identity, Peer: p.Peer, AllowPlaintext: true})
		accepted := false
		if e == nil {
			ctx, cancel := context.WithTimeout(tunnel.WithScope(context.Background(), p.Scope), 2*time.Second)
			if p.UDP {
				c, err := client.OpenPacketStreamContext(ctx, p.Host, p.Port)
				if err == nil {
					accepted = true
					c.Close()
				}
			} else {
				c, err := client.OpenStreamContext(ctx, p.Host, p.Port)
				if err == nil {
					accepted = true
					c.Close()
				}
			}
			cancel()
			client.Close()
		}
		results = append(results, map[string]interface{}{"protocol": p.Protocol, "udp": p.UDP, "accepted": accepted})
	}
	json.NewEncoder(os.Stdout).Encode(results)
}
