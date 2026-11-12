package agent

import (
	"errors"
	"net"
	"net/url"
	"hyperrelay/pkg/tunnel"
)

func validateControlTrust(raw string, trustPrivate bool) error {
	parsed, e := url.Parse(raw)
	if e != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("invalid control URL")
	}
	switch parsed.Scheme {
	case "https", "wss":
		return nil
	case "http", "ws":
		address := parsed.Host
		if parsed.Port() == "" {
			address = net.JoinHostPort(parsed.Hostname(), "80")
		}
		if trustPrivate && tunnel.PrivateAddress(address) {
			return nil
		}
		return errors.New("plaintext control requires explicit trusted private network")
	default:
		return errors.New("unsupported control URL scheme")
	}
}
