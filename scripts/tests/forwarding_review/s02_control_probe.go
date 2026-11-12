//go:build ignore

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"net"
	"net/http"
	"hyperrelay/pkg/protocol"
	"hyperrelay/pkg/tunnel"
	"os"
	"strings"
	"time"
)

type settings struct {
	Master, Admin, Token string
	Group                uint
}

func authenticate(master, token string) (*websocket.Conn, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, e := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(master, "http")+"/api/v1/client/ws", nil)
	if e != nil {
		return nil, false, e
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	identity := tunnel.NewIdentity()
	e = conn.WriteJSON(protocol.Message{Type: protocol.MsgTypeAuth, Payload: protocol.AuthPayload{Token: token, SecurityVersion: 1, TunnelPublicKey: identity.PublicKey(), PolicyVersion: 1}})
	if e != nil {
		conn.Close()
		return nil, false, e
	}
	var message struct{ Payload protocol.AuthRespPayload }
	if e = conn.ReadJSON(&message); e != nil {
		conn.Close()
		return nil, false, e
	}
	return conn, message.Payload.Success, nil
}
func main() {
	var input settings
	if json.NewDecoder(os.Stdin).Decode(&input) != nil {
		os.Exit(2)
	}
	result := map[string]bool{}
	conn, ok, e := authenticate(input.Master, input.Token)
	if e != nil || !ok {
		fmt.Fprintln(os.Stderr, "initial test principal authentication failed")
		os.Exit(1)
	}
	defer conn.Close()
	result["initial_authenticated"] = true
	request, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/v1/admin/devicegroup/%d/reset_token", input.Master, input.Group), bytes.NewReader([]byte("{}")))
	request.Header.Set("Authorization", input.Admin)
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 5 * time.Second}
	response, e := client.Do(request)
	if e != nil {
		fmt.Fprintln(os.Stderr, "test token reset failed")
		os.Exit(1)
	}
	var reset struct {
		Code int
		Data string
	}
	e = json.NewDecoder(response.Body).Decode(&reset)
	response.Body.Close()
	if e != nil || reset.Code != 0 || reset.Data == "" {
		fmt.Fprintln(os.Stderr, "test token reset rejected")
		os.Exit(1)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, _, e = conn.ReadMessage()
		if e != nil {
			var timeout net.Error
			result["existing_connection_closed"] = !(errors.As(e, &timeout) && timeout.Timeout())
			break
		}
	}
	old, oldAccepted, e := authenticate(input.Master, input.Token)
	if e == nil {
		old.Close()
		result["old_token_rejected"] = !oldAccepted
	}
	renewed, newAccepted, e := authenticate(input.Master, reset.Data)
	if e == nil {
		renewed.Close()
		result["new_token_authenticated"] = newAccepted
	}
	json.NewEncoder(os.Stdout).Encode(result)
	if len(result) != 4 {
		os.Exit(1)
	}
	for _, v := range result {
		if !v {
			os.Exit(1)
		}
	}
}
