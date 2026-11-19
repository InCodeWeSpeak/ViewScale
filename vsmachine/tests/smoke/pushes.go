package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What a write pushes to the Devices it changes, against a stand-in Device
// this run connects itself: a row with a key the run made, and a socket signed
// with it that answers what a daemon answers. No computer is behind it, so it
// belongs to the fast tier. Nothing is said on a schedule, so each push is
// checked to arrive at once, within seconds.
//
// Access ending closes what the ended Session had open -- a person's channel
// and an agent's held one. A Policy assigned, and then edited, is offered.
// Removing a Device closes it with 4410, which a daemon takes as being gone,
// and so does the next connect it makes.
func pushesSuite(s *session) {
	const suite = "pushes"
	check(suite, "an ended Session's channels close at once, at the client and the Device", func() error {
		m, err := standIn(s)
		if err != nil {
			return err
		}
		defer m.remove()

		// A person's channel, and an agent's held one, each on a Session of
		// its own.
		viewer, viewerChannel, err := openViewer(s.as("owner-watch"), m.id)
		if err != nil {
			return err
		}
		defer viewer.Close(1000, "done")
		agent := s.as("owner-agent-held")
		if _, err := agent.toolDone("instructions_list", map[string]any{"device": m.id}); err != nil {
			return err
		}
		if _, err := agent.toolDone("connect", map[string]any{"device": m.id}); err != nil {
			return err
		}
		agentChannel := m.opened("agent")
		if agentChannel == "" {
			return errors.New("the agent's connect opened no channel on the Device")
		}

		viewerSaid := make(chan string, 1)
		go func() { viewerSaid <- closeOf(viewer) }()
		for _, name := range []string{"owner-watch", "owner-agent-held"} {
			if _, err := s.want(204, "DELETE", "/api/sessions/"+s.seed.id[name], nil); err != nil {
				return err
			}
		}
		select {
		case said := <-viewerSaid:
			if said != "Disconnected." {
				return fmt.Errorf("the channel closed saying %q, wanted \"Disconnected.\"", said)
			}
		case <-time.After(10 * time.Second):
			return errors.New("the channel was still open ten seconds after its Session was revoked")
		}
		return m.waitClosed(10*time.Second, viewerChannel, agentChannel)
	})

	check(suite, "a Policy assigned to the Device, and then edited, is offered at once", func() error {
		m, err := standIn(s)
		if err != nil {
			return err
		}
		out, err := s.want(201, "POST", "/api/policies", map[string]any{"name": "smoke-pushed-" + lower(6)})
		if err != nil {
			m.remove()
			return err
		}
		policy, _ := out["id"].(string)
		// The Device first, so the Policy holds nothing when it is deleted.
		defer func() {
			m.remove()
			s.call("DELETE", "/api/policies/"+policy, nil)
		}()
		m.offer(time.Second)
		if _, err := s.want(204, "PATCH", "/api/devices/"+m.id, map[string]any{"policy_id": policy}); err != nil {
			return err
		}
		offered := m.offer(10 * time.Second)
		if offered == nil || offered["id"] != policy {
			return fmt.Errorf("offered %v once assigned, wanted %s", offered, policy)
		}
		if _, err := s.want(204, "PATCH", "/api/policies/"+policy, map[string]any{"person_commands": "off"}); err != nil {
			return err
		}
		if offered := m.offer(10 * time.Second); offered == nil || offered["person_commands"] != "off" {
			return fmt.Errorf("offered %v once edited, wanted person_commands off", offered)
		}
		return nil
	})

	check(suite, "a removed Device is closed with 4410 at once, and so is its next connect", func() error {
		m, err := standIn(s)
		if err != nil {
			return err
		}
		defer m.remove()
		if _, err := s.want(204, "PATCH", "/api/devices/"+m.id, map[string]any{"archived": true}); err != nil {
			return err
		}
		for _, when := range []string{"once archived", "connecting archived"} {
			select {
			case code := <-m.gone:
				if code != 4410 {
					return fmt.Errorf("the Device's socket closed %d %s, wanted 4410", code, when)
				}
			case <-time.After(10 * time.Second):
				return fmt.Errorf("the Device's socket was still open ten seconds %s", when)
			}
			if when == "once archived" {
				if err := m.dial(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// fakeDevice is a stand-in Device's socket: it answers every request the
// object makes but an offer, and notes the channels it is asked to open and
// to close and the Policies it is offered.
type fakeDevice struct {
	id   string
	key  ed25519.PrivateKey
	conn *ws.Conn
	gone chan int
	// offers is each Policy offered, as handed over.
	offers chan map[string]any

	mu     sync.Mutex
	opens  map[string]string // channel: audience
	closes map[string]bool
}

// firstPolicy is, as SQL, the Policy a Device written straight to the
// database takes: the Default Policy made at first start, or else the first.
// A Segment has no Policy of its own to take.
const firstPolicy = "(SELECT policies.id FROM policies ORDER BY policies.name = 'Default Policy' DESC, policies.id LIMIT 1)"

// standIn makes a Device row with a key of the run's own, installed in the
// oldest Segment under the Default Policy (or else the first), as a permanent
// code naming both would seat it, and connects as it. A Device with no Policy lets nobody
// connect, and one not installed is a session.
func standIn(s *session) (*fakeDevice, error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	id := "mch_smk" + lower(9)
	now := time.Now().Unix()
	if _, err := sql(fmt.Sprintf(
		`INSERT INTO devices (id,name,hostname,os,arch,public_key,installed,segment_id,policy_id,created_at,offline_since,vsmachine_version)
		 SELECT %s,%s,'smoke','linux','amd64',%s,1,segments.id,`+firstPolicy+`,%d,%d,'0.0.0'
		   FROM segments ORDER BY segments.created_at LIMIT 1`,
		quote(id), quote("smoke-pushes-"+lower(6)), quote(wire.B64.EncodeToString(public)), now, now-60)); err != nil {
		return nil, err
	}
	m := &fakeDevice{id: id, key: private, gone: make(chan int, 2), offers: make(chan map[string]any, 16), opens: map[string]string{}, closes: map[string]bool{}}
	if err := m.dial(); err != nil {
		m.remove()
		return nil, err
	}
	return m, nil
}

// dial connects as the Device, signed with its key, and reads what it is
// told until the socket closes.
func (m *fakeDevice) dial() error {
	at := strconv.FormatInt(time.Now().Unix(), 10)
	facts, _ := json.Marshal(map[string]any{"installed": true, "run_as": "user", "version": "0.0.0", "os": "linux", "hostname": "smoke", "arch": "amd64"})
	h := http.Header{}
	h.Set("X-Device-Time", at)
	h.Set("X-Device-Signature", wire.B64.EncodeToString(ed25519.Sign(m.key, []byte("viewscale-connect-1\n"+m.id+"\n"+at))))
	h.Set("X-Device-Facts", wire.B64.EncodeToString(facts))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, _, err := ws.Dial(ctx, strings.Replace(*appServer, "http", "ws", 1)+"/api/daemon/"+url.PathEscape(m.id)+"/connect", h)
	if err != nil {
		return fmt.Errorf("connecting as the stand-in Device: %v", err)
	}
	m.conn = conn
	go m.read(conn)
	return nil
}

// read answers what the object asks, as a daemon would, until the socket
// closes, and says how it closed.
func (m *fakeDevice) read(conn *ws.Conn) {
	for {
		kind, payload, err := conn.ReadMessage()
		if err != nil {
			code := 0
			var c *ws.CloseError
			if errors.As(err, &c) {
				code = c.Code
			}
			m.gone <- code
			return
		}
		if kind != ws.OpText {
			continue
		}
		var said struct {
			ID     *int64 `json:"id"`
			Method string `json:"method"`
			Params struct {
				ChannelID string         `json:"channel_id"`
				Audience  string         `json:"audience"`
				Policy    map[string]any `json:"policy"`
			} `json:"params"`
		}
		if json.Unmarshal(payload, &said) != nil {
			continue
		}
		m.mu.Lock()
		switch said.Method {
		case "channel.open":
			m.opens[said.Params.ChannelID] = said.Params.Audience
		case "channel.close":
			m.closes[said.Params.ChannelID] = true
		}
		m.mu.Unlock()
		if said.Method == "policy.set" {
			select {
			case m.offers <- said.Params.Policy:
			default:
			}
			continue
		}
		if said.ID != nil {
			reply, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": *said.ID, "result": map[string]any{}})
			conn.WriteMessage(ws.OpText, reply)
		}
	}
}

// offer is the next Policy offered within wait, or nil.
func (m *fakeDevice) offer(wait time.Duration) map[string]any {
	select {
	case p := <-m.offers:
		return p
	case <-time.After(wait):
		return nil
	}
}

// opened is the channel the object asked this Device to open for an
// audience, or nothing.
func (m *fakeDevice) opened(audience string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	for channel, a := range m.opens {
		if a == audience {
			return channel
		}
	}
	return ""
}

func (m *fakeDevice) closedChannels() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for channel := range m.closes {
		out = append(out, channel)
	}
	return out
}

// waitClosed waits for the object to have told this Device to close every
// one of these channels.
func (m *fakeDevice) waitClosed(within time.Duration, channels ...string) error {
	deadline := time.Now().Add(within)
	for {
		m.mu.Lock()
		var open []string
		for _, c := range channels {
			if !m.closes[c] {
				open = append(open, c)
			}
		}
		m.mu.Unlock()
		if len(open) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the Device was never told to close %v", open)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// remove closes the socket and deletes the row and its trail.
func (m *fakeDevice) remove() {
	if m.conn != nil {
		m.conn.Close(1000, "done")
	}
	sql(fmt.Sprintf("UPDATE mcp_sessions SET held_device_id=NULL,held_channel_id=NULL WHERE held_device_id=%s;\nDELETE FROM audit WHERE device_id=%s;\nDELETE FROM devices WHERE id=%s",
		quote(m.id), quote(m.id), quote(m.id)))
}

// openViewer opens a person's channel to a Device and waits for its word
// that it opened: the socket, and the channel's id.
func openViewer(c caller, deviceID string) (*ws.Conn, string, error) {
	h := http.Header{}
	h.Set("Cookie", c.cookie)
	h.Set("Origin", *appServer)
	key := make([]byte, 32)
	rand.Read(key)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	address := strings.Replace(*appServer, "http", "ws", 1) + "/api/devices/" + deviceID + "/connect?" +
		url.Values{"viewerKey": {wire.B64.EncodeToString(x25519Public(key))}}.Encode()
	conn, _, err := ws.Dial(ctx, address, h)
	if err != nil {
		return nil, "", err
	}
	for {
		kind, payload, err := conn.ReadMessage()
		if err != nil {
			return nil, "", err
		}
		if kind != ws.OpText {
			continue
		}
		var said struct {
			Method string `json:"method"`
			Params struct {
				ChannelID string `json:"channel_id"`
				Reason    string `json:"reason"`
				Code      string `json:"code"`
			} `json:"params"`
		}
		json.Unmarshal(payload, &said)
		if said.Method != "channel.open.ok" {
			conn.Close(1000, "done")
			return nil, "", fmt.Errorf("the channel answered %s %s (%s)", said.Method, said.Params.Reason, said.Params.Code)
		}
		return conn, said.Params.ChannelID, nil
	}
}

// closeOf reads a viewer's socket until it closes, and answers the reason its
// channel.close gave, or how the socket ended without one.
func closeOf(conn *ws.Conn) string {
	for {
		kind, payload, err := conn.ReadMessage()
		if err != nil {
			return "no channel.close: " + err.Error()
		}
		if kind != ws.OpText {
			continue
		}
		var said struct {
			Method string `json:"method"`
			Params struct {
				Reason string `json:"reason"`
			} `json:"params"`
		}
		if json.Unmarshal(payload, &said) == nil && said.Method == "channel.close" {
			return said.Params.Reason
		}
	}
}
