package routes_test

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// standIn is a daemon: what a Device's service says on its socket.
type standIn struct {
	t  *testing.T
	id string
	c  *websocket.Conn
	// keys seal its socket; agents are the agents' channels' keys, by
	// channel.
	keys   *common.Socket
	agents map[string]*standInKeys
	// held is what was read while waiting to be taken, read again first.
	held []heldMessage
	// closedWith is how it closed while waiting to be taken.
	closedWith websocket.StatusCode
}

var b64 = base64.RawURLEncoding

// testServerKey is the server key of every world here, so a stand-in can
// seal its socket with it.
var testServerKey, _ = ecdh.X25519().GenerateKey(rand.Reader)

// deviceKey is a Device's key: its public half as it joins, and the key.
func deviceKey() ([]byte, *ecdh.PrivateKey, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	return key.PublicKey().Bytes(), key, nil
}

// joined is a Device joined with a permanent code, with its key.
func (w *world) joined(srv *httptest.Server) (string, *ecdh.PrivateKey) {
	w.t.Helper()
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})["code"]
	pub, priv, _ := deviceKey()
	out := w.want(200, "", "", "POST", "/api/daemon", map[string]any{
		"code": code, "installed": true, "hostname": "desk", "os": "linux", "arch": "amd64", "publicKey": b64.EncodeToString(pub),
	})
	return out["deviceId"].(string), priv
}

func dial(t *testing.T, srv *httptest.Server, path string, h http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+path, &websocket.DialOptions{HTTPHeader: h})
}

// connectDaemon is the Device's sealed connection, as the daemon makes it:
// a one-time key on the upgrade, the socket's keys from the app server's
// answer, and what the computer is said first.
func connectDaemon(t *testing.T, srv *httptest.Server, id string, key *ecdh.PrivateKey) (*standIn, *http.Response, error) {
	t.Helper()
	_, once, _ := deviceKey()
	h := http.Header{}
	h.Set("X-Device-Key", b64.EncodeToString(once.PublicKey().Bytes()))
	c, res, err := dial(t, srv, "/api/daemon/"+id+"/connect", h)
	if err != nil {
		return nil, res, err
	}
	c.SetReadLimit(1 << 24)
	serverOnce, _ := b64.DecodeString(res.Header.Get("X-ViewScale-Key"))
	keys, err := common.DeviceSocket(key, once, testServerKey.PublicKey().Bytes(), serverOnce, id)
	if err != nil {
		t.Fatal(err)
	}
	d := &standIn{t: t, id: id, c: c, keys: keys, agents: map[string]*standInKeys{}}
	d.say(map[string]any{"jsonrpc": "2.0", "method": "device.hello", "params": map[string]any{
		"installed": true, "version": "1.2.3", "hostname": "desk", "os": "linux", "arch": "amd64", "local_ips": []string{"10.0.0.5"}}})
	// Taken once a ping is answered; what came before the pong is read again.
	d.write(websocket.MessageText, []byte("ping"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		typ, b, err := d.readSocket(ctx)
		if err != nil {
			// Closed without being taken, as a key that is not the Device's is.
			d.closedWith = websocket.CloseStatus(err)
			return d, res, nil
		}
		if string(b) == "pong" {
			return d, res, nil
		}
		d.held = append(d.held, heldMessage{typ, b})
	}
}

type heldMessage struct {
	typ websocket.MessageType
	b   []byte
}

// read is the next message, opened.
func (d *standIn) read(ctx context.Context) (websocket.MessageType, []byte, error) {
	if len(d.held) > 0 {
		m := d.held[0]
		d.held = d.held[1:]
		return m.typ, m.b, nil
	}
	return d.readSocket(ctx)
}

// readSocket is the next message off the socket, opened.
func (d *standIn) readSocket(ctx context.Context) (websocket.MessageType, []byte, error) {
	typ, sealed, err := d.c.Read(ctx)
	if err != nil {
		return typ, nil, err
	}
	plain, err := d.keys.Open(byte(typ), sealed)
	return typ, plain, err
}

// write sends b, sealed.
func (d *standIn) write(typ websocket.MessageType, b []byte) error {
	return d.c.Write(context.Background(), typ, d.keys.Seal(byte(typ), b))
}

// standInKeys are an agent's channel's keys at the Device's end, derived as
// vsdaemon/src/seal derives them.
type standInKeys struct{ toViewer, toDevice cipher.AEAD }

// openAgent answers an agent's channel.open as the Device does: with a key
// of its own for the channel, the channel's keys derived from it and the
// viewer key the app server sent.
func (d *standIn) openAgent(open rpc) {
	d.t.Helper()
	viewer, err := b64.DecodeString(fmt.Sprint(open.Params["viewer_key"]))
	if err != nil {
		d.t.Fatalf("viewer_key %v", open.Params["viewer_key"])
	}
	mine, _ := ecdh.X25519().GenerateKey(rand.Reader)
	peer, err := ecdh.X25519().NewPublicKey(viewer)
	if err != nil {
		d.t.Fatal(err)
	}
	shared, _ := mine.ECDH(peer)
	side := func(direction string) cipher.AEAD {
		key, _ := hkdf.Key(sha256.New, shared, []byte(fmt.Sprint(open.Params["channel_id"])), "viewscale-channel-2\n"+direction, 32)
		block, _ := aes.NewCipher(key)
		aead, _ := cipher.NewGCM(block)
		return aead
	}
	d.agents[fmt.Sprint(open.Params["channel_id"])] = &standInKeys{toViewer: side("to-viewer"), toDevice: side("to-device")}
	d.say(map[string]any{"jsonrpc": "2.0", "id": *open.ID, "result": map[string]any{"deviceKey": b64.EncodeToString(mine.PublicKey().Bytes())}})
}

// nextAsk is the next agent.ask, opened: its params are its channel, method
// and params as an agent asked them.
func (d *standIn) nextAsk() rpc {
	d.t.Helper()
	ask := d.next("agent.ask")
	channel := fmt.Sprint(ask.Params["channel_id"])
	k := d.agents[channel]
	raw, _ := b64.DecodeString(fmt.Sprint(ask.Params["sealed"]))
	if k == nil || len(raw) < 12 {
		d.t.Fatalf("ask not sealed: %v", ask.Params)
	}
	plain, err := k.toDevice.Open(nil, raw[:12], raw[12:], nil)
	if err != nil {
		d.t.Fatalf("ask did not open: %v", err)
	}
	var inner map[string]any
	json.Unmarshal(plain, &inner)
	ask.Params = map[string]any{"channel_id": channel, "method": inner["method"], "params": inner["params"]}
	return ask
}

// answerAsk answers ask with result, sealed as the Device seals it.
func (d *standIn) answerAsk(ask rpc, result any) {
	d.t.Helper()
	plain, _ := json.Marshal(result)
	nonce := make([]byte, 12)
	rand.Read(nonce)
	sealed := d.agents[fmt.Sprint(ask.Params["channel_id"])].toViewer.Seal(nonce, nonce, plain, nil)
	d.say(map[string]any{"jsonrpc": "2.0", "id": *ask.ID, "result": map[string]any{"sealed": b64.EncodeToString(sealed)}})
}

type rpc struct {
	ID     *int64         `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

// next is the next text message of a method, skipping others.
func (d *standIn) next(method string) rpc {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		typ, b, err := d.read(ctx)
		if err != nil {
			d.t.Fatalf("waiting for %s: %v", method, err)
		}
		if typ != websocket.MessageText {
			continue
		}
		var m rpc
		json.Unmarshal(b, &m)
		if m.Method == method {
			return m
		}
	}
}

// quiet fails if the Device is told method in answer to what it said
// before: a ping's pong comes after anything that sent.
func (d *standIn) quiet(method string) {
	d.t.Helper()
	d.write(websocket.MessageText, []byte("ping"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		typ, b, err := d.read(ctx)
		if err != nil {
			d.t.Fatalf("waiting for pong: %v", err)
		}
		if string(b) == "pong" {
			return
		}
		var m rpc
		if typ == websocket.MessageText && json.Unmarshal(b, &m) == nil && m.Method == method {
			d.t.Fatalf("told %s %v", method, m.Params)
		}
	}
}

// closed is how the socket closed, whatever was said on it first.
func (d *standIn) closed() websocket.StatusCode {
	d.t.Helper()
	if d.closedWith != 0 {
		return d.closedWith
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := d.c.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

func (d *standIn) say(v any) {
	d.t.Helper()
	b, _ := json.Marshal(v)
	if err := d.write(websocket.MessageText, b); err != nil {
		d.t.Fatal(err)
	}
}

func (w *world) viewer(srv *httptest.Server, user, device string) (*websocket.Conn, *http.Response, error) {
	w.t.Helper()
	h := http.Header{"Cookie": {w.cookies[user]}}
	return dial(w.t, srv, w.path("/devices/"+device+"/connect")+"?viewerKey=key", h)
}

func readText(t *testing.T, c *websocket.Conn) rpc {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ == websocket.MessageText {
			var m rpc
			json.Unmarshal(b, &m)
			return m
		}
	}
}

func TestADeviceFromJoinToGone(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)

	// Another key's socket is closed having taken nothing.
	_, other, _ := deviceKey()
	if o, _, err := connectDaemon(t, srv, id, other); err != nil || o.closed() != 4401 {
		t.Fatalf("another key: %v", err)
	}
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}

	// Told what it carries, which is nothing, before its own Policy: a Device
	// that pressed Get Policy takes its Jump Devices' until it takes its own.
	if jumpDevice := d.next("jump_devices.set"); len(jumpDevice.Params["devices"].([]any)) != 0 {
		t.Fatalf("jump_devices.set said %v", jumpDevice.Params)
	}

	// Offered its Policy; its answer is what it holds, and it then reads as
	// compliant.
	offer := d.next("policy.set")
	hash := offer.Params["hash"].(string)
	// The Default Policy a new install starts with allows everything.
	if offer.Params["policy"].(map[string]any)["agent_elevate"] != "allow" {
		t.Fatalf("offered %v", offer.Params)
	}
	d.say(map[string]any{"jsonrpc": "2.0", "id": *offer.ID, "result": map[string]any{"accepts_updates": true, "hash": hash}})
	compliant := func() bool {
		_, list := w.as(w.owner, "GET", w.path("/devices?id="+id), nil)
		return list["devices"].([]any)[0].(map[string]any)["compliant"] == float64(1)
	}
	for i := 0; i < 100 && !compliant(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !compliant() {
		t.Fatal("the Device does not read as holding its Policy")
	}

	// A ping is answered.
	d.write(websocket.MessageText, []byte("ping"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, b, err := d.read(ctx); err != nil || string(b) != "pong" {
		t.Fatalf("ping answered %q, %v", b, err)
	}

	// A person's channel: opened by the Device, then bytes both ways, framed
	// on the Device's socket and bare on the viewer's.
	v, _, err := w.viewer(srv, w.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	open := d.next("channel.open")
	channel := open.Params["channel_id"].(string)
	if open.Params["audience"] != "person" || open.Params["viewer_key"] != "key" || open.Params["who"] != "Owner" {
		t.Fatalf("opened with %v", open.Params)
	}
	d.say(map[string]any{"jsonrpc": "2.0", "id": *open.ID, "result": map[string]any{"uses": []string{"screen"}}})
	// No STUN is an empty list: a browser refuses a server with no URLs.
	if ok := readText(t, v); ok.Method != "channel.open.ok" || ok.Params["channel_id"] != channel || !reflect.DeepEqual(ok.Params["ice_servers"], []any{}) {
		t.Fatalf("the viewer was told %+v", ok)
	}
	v.Write(context.Background(), websocket.MessageBinary, []byte("sealed up"))
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	typ, framed, err := d.read(ctx2)
	if err != nil || typ != websocket.MessageBinary || !strings.HasSuffix(string(framed), channel+"sealed up") || string(framed[:4]) != "VSF1" {
		t.Fatalf("the Device read %q, %v", framed, err)
	}
	d.write(websocket.MessageBinary, append(append([]byte("VSF1"), byte(len(channel))), append([]byte(channel), "sealed down"...)...))
	ctx3, cancel3 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel3()
	if _, b, err := v.Read(ctx3); err != nil || string(b) != "sealed down" {
		t.Fatalf("the viewer read %q, %v", b, err)
	}
	_, audit := w.as(w.owner, "GET", w.path("/audit?device_id="+id), nil)
	row := audit["audit"].([]any)[0].(map[string]any)
	if row["status"] != float64(101) || row["payload"] != `{"client":"browser"}` || row["device_name"] == nil || row["connection_id"] == nil {
		t.Fatalf("the channel's trail row: %v", row)
	}
	// Renaming the Device later leaves the name the row was written with.
	w.exec("UPDATE devices SET name='renamed' WHERE id=?", id)
	_, audit = w.as(w.owner, "GET", w.path("/audit?device_id="+id), nil)
	if again := audit["audit"].([]any)[0].(map[string]any); again["device_name"] != row["device_name"] {
		t.Fatalf("the row reads %v after a rename, was %v", again["device_name"], row["device_name"])
	}

	// A Session revoked closes its channel at once, at both ends.
	var session string
	w.db.QueryRow("SELECT id FROM sessions WHERE user_id=? AND kind='person'", w.owner).Scan(&session)
	w.want(204, "", w.owner, "DELETE", w.path("/sessions/"+session), nil)
	if c := d.next("channel.close"); c.Params["channel_id"] != channel || c.Params["reason"] != "Disconnected." {
		t.Fatalf("the Device was told %+v", c)
	}
	if c := readText(t, v); c.Method != "channel.close" || c.Params["reason"] != "Disconnected." {
		t.Fatalf("the viewer was told %+v", c)
	}
	w.exec("UPDATE sessions SET revoked_at=NULL WHERE user_id=?", w.owner)

	// A Policy edited is offered at once.
	_, list := w.as(w.owner, "GET", w.path("/devices?id="+id), nil)
	policy := list["devices"].([]any)[0].(map[string]any)["policy_id"].(string)
	w.want(204, "", w.owner, "PATCH", w.path("/policies/"+policy), map[string]any{"agent_elevate": "off"})
	edited := d.next("policy.set")
	if edited.Params["hash"] == hash || edited.Params["policy"].(map[string]any)["agent_elevate"] != "off" {
		t.Fatalf("offered %v", edited.Params)
	}

	// Deleted, it is told it is gone at once, by 4410, and a connect after is
	// 410; its activity stays.
	w.want(204, "", w.owner, "DELETE", w.path("/devices/"+id), nil)
	if code := d.closed(); code != 4410 {
		t.Fatalf("closed with %v", code)
	}
	var kept int
	w.db.QueryRow("SELECT COUNT(*) FROM audit WHERE device_id=?", id).Scan(&kept)
	if kept == 0 {
		t.Fatal("its activity went with it")
	}
	if _, res, err := connectDaemon(t, srv, id, key); err == nil || res.StatusCode != 410 {
		t.Fatalf("a deleted Device connecting: %v %v", res, err)
	}
}

// STUN_URLS reach both ends of a channel as one server.
// A Device is told the release this app server runs as it connects, with
// the hash of its own platform's build, on its sealed socket; with no
// release known, nothing is said.
func TestConnectSaysTheRelease(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	defer func(was string) { common.Version = was }(common.Version)
	common.ReleaseBuilds["linux-amd64"] = strings.Repeat("ab", 32)
	defer delete(common.ReleaseBuilds, "linux-amd64")
	for _, version := range []string{"0.200.0", ""} {
		common.Version = version
		id, key := w.joined(srv)
		d, _, err := connectDaemon(t, srv, id, key)
		if err != nil {
			t.Fatal(err)
		}
		if version == "" {
			d.quiet("release.set")
		} else if said := d.next("release.set"); said.Params["version"] != version || said.Params["sha256"] != strings.Repeat("ab", 32) {
			t.Fatalf("release.set %v", said.Params)
		}
		d.c.Close(websocket.StatusNormalClosure, "")
	}
}

// A Device is given the app server's X25519 key as it joins, and a key that
// is not one refuses the join.
func TestDeviceIsGivenTheServerPublicKey(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})["code"]
	w.want(400, "publicKey must be an X25519 public key in base64url.", "", "POST", "/api/daemon", map[string]any{
		"code": code, "installed": true, "hostname": "desk", "os": "linux", "arch": "amd64", "publicKey": "short",
	})
	pub, priv, _ := deviceKey()
	out := w.want(200, "", "", "POST", "/api/daemon", map[string]any{
		"code": code, "installed": true, "hostname": "desk", "os": "linux", "arch": "amd64", "publicKey": b64.EncodeToString(pub),
	})
	if out["serverPublicKey"] != w.release || w.release != base64.StdEncoding.EncodeToString(testServerKey.PublicKey().Bytes()) {
		t.Fatalf("joined with server key %v, wanted %q", out["serverPublicKey"], w.release)
	}
	d, _, err := connectDaemon(t, srv, out["deviceId"].(string), priv)
	if err != nil {
		t.Fatal(err)
	}
	defer d.c.Close(websocket.StatusNormalClosure, "")
	d.next("policy.set")
}

// A socket whose first message does not open with the Device's key is
// closed with 4401 having taken nothing: the Device's own socket stays, and
// a message copied from it opens nothing either.
func TestAConnectNotProvenTakesNothing(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	defer d.c.Close(websocket.StatusNormalClosure, "")
	d.next("policy.set")
	_, other, _ := deviceKey()
	impostor, _, err := connectDaemon(t, srv, id, other)
	if err != nil {
		t.Fatal(err)
	}
	if code := impostor.closed(); code != 4401 {
		t.Fatalf("another key's socket closed %d", code)
	}
	d.quiet("channel.close")
	// The same bytes again, as a copy off the wire would be, close the socket.
	sealed := d.keys.Seal(byte(websocket.MessageText), []byte("ping"))
	d.c.Write(context.Background(), websocket.MessageText, sealed)
	d.c.Write(context.Background(), websocket.MessageText, sealed)
	if code := d.closed(); code != websocket.StatusPolicyViolation {
		t.Fatalf("a message read twice closed %d", code)
	}
}

func TestSTUNServers(t *testing.T) {
	w := newWorld(t, "-stun-urls", "stun:a.example:3478")
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	offer := d.next("policy.set")
	d.say(map[string]any{"jsonrpc": "2.0", "id": *offer.ID, "result": map[string]any{"accepts_updates": true, "hash": offer.Params["hash"]}})
	v, _, err := w.viewer(srv, w.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"urls": []any{"stun:a.example:3478"}}}
	open := d.next("channel.open")
	if !reflect.DeepEqual(open.Params["ice_servers"], want) {
		t.Fatalf("the Device was told %+v", open.Params)
	}
	d.say(map[string]any{"jsonrpc": "2.0", "id": *open.ID, "result": map[string]any{"uses": []string{"screen"}}})
	if ok := readText(t, v); !reflect.DeepEqual(ok.Params["ice_servers"], want) {
		t.Fatalf("the viewer was told %+v", ok)
	}
}

func TestOfflineAndSessions(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)

	// Never connected, it is offline.
	if _, res, err := w.viewer(srv, w.owner, id); err == nil || res.StatusCode != 409 {
		t.Fatalf("an offline Device answered %v %v", res, err)
	}
	// Connected, then its socket drops: offline again, and a viewer's channel
	// goes with it.
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	v, _, err := w.viewer(srv, w.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	d.next("channel.open")
	d.c.CloseNow()
	if c := readText(t, v); c.Method != "channel.close" || c.Params["reason"] != "Offline." {
		t.Fatalf("the viewer was told %+v", c)
	}
	var offline int64
	for i := 0; i < 100 && offline == 0; i++ {
		w.db.QueryRow("SELECT COALESCE(offline_since,0) FROM device_connections WHERE device_id=? AND protocol='daemon'", id).Scan(&offline)
		time.Sleep(10 * time.Millisecond)
	}
	if offline == 0 {
		t.Fatal("no offline_since")
	}

	// A redial replaces the socket before it: the old one is closed, and the
	// Device stays online.
	first, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	first.next("policy.set")
	second, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	second.next("policy.set")
	if code := first.closed(); code != websocket.StatusServiceRestart {
		t.Fatalf("the replaced socket: %v", code)
	}
	second.c.CloseNow()
}

// What a Device says it holds is answered with its Policy only when that is
// news: not while an offer of it is unanswered, nor to one that declined it,
// until it says it takes updates again.
func TestReportedState(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	offer := d.next("policy.set")
	state := func(accepts bool) {
		d.say(map[string]any{"jsonrpc": "2.0", "method": "policy.state", "params": map[string]any{"hash": "old", "accepts_updates": accepts}})
	}
	state(true)
	d.quiet("policy.set")
	d.say(map[string]any{"jsonrpc": "2.0", "id": *offer.ID, "result": map[string]any{"accepts_updates": false, "hash": "old"}})
	state(false)
	d.quiet("policy.set")
	state(true)
	if again := d.next("policy.set"); again.Params["hash"] != offer.Params["hash"] {
		t.Fatalf("offered %v", again.Params)
	}
}

// Access taken away closes what it let in at once, and a time frame ending,
// which writes nothing, closes it when it ends.
func TestAccessTakenAwayCloses(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	open := func() string {
		t.Helper()
		v, _, err := w.viewer(srv, w.member, id)
		if err != nil {
			t.Fatal(err)
		}
		o := d.next("channel.open")
		d.say(map[string]any{"jsonrpc": "2.0", "id": *o.ID, "result": map[string]any{}})
		readText(t, v)
		return o.Params["channel_id"].(string)
	}
	closed := func(channel string) {
		t.Helper()
		if c := d.next("channel.close"); c.Params["channel_id"] != channel || c.Params["reason"] != "Disconnected." {
			t.Fatalf("the Device was told %+v", c)
		}
	}
	var segment string
	w.db.QueryRow("SELECT segment_id FROM devices WHERE id=?", id).Scan(&segment)

	// The member's Segment taken away.
	channel := open()
	w.want(204, "", w.owner, "DELETE", w.path("/members/"+w.member+"/segments/"+segment), nil)
	closed(channel)

	// Given back, then a time frame ending three seconds on.
	w.want(201, "", w.owner, "POST", w.path("/members/"+w.member+"/segments/"+segment), nil)
	channel = open()
	w.want(204, "", w.owner, "PATCH", w.path("/members/"+w.member), map[string]any{"active_until": time.Now().Unix() + 2})
	closed(channel)
}

func TestInviteEndsWithItsHost(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")

	// Not connected, nobody invites.
	w.want(409, "Invites requires an open channel.", w.owner, "POST", w.path("/devices/"+id+"/invites"), map[string]any{"name": "Pat"})
	v, _, err := w.viewer(srv, w.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	open := d.next("channel.open")
	d.say(map[string]any{"jsonrpc": "2.0", "id": *open.ID, "result": map[string]any{}})
	readText(t, v)
	made := w.want(201, "", w.owner, "POST", w.path("/devices/"+id+"/invites"), map[string]any{"name": "Pat"})
	link := made["link"].(string)
	token := link[strings.LastIndex(link, "/")+1:]
	invite := made["id"].(string)
	if want := "/guests/" + id + "/" + invite + "/" + token; !strings.HasSuffix(link, want) {
		t.Fatalf("the link is %s", link)
	}
	own := "/api/guests/" + invite
	join := own + "/join"

	// The link is joined once, for a Connection that reaches this one Device
	// and nothing else; the token at another invite is no link.
	wrong := httptest.NewRecorder()
	w.h.ServeHTTP(wrong, httptest.NewRequest("POST", "/api/guests/inv_none/join", strings.NewReader(`{"token":"`+token+`"}`)))
	if wrong.Code != 404 {
		t.Fatalf("another invite's path: %d %s", wrong.Code, wrong.Body)
	}
	r := httptest.NewRequest("POST", join, strings.NewReader(`{"token":"`+token+`"}`))
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	cookie := strings.SplitN(rec.Header().Get("Set-Cookie"), ";", 2)[0]
	if rec.Code != 200 || cookie == "" || !strings.Contains(rec.Body.String(), `"name":"Pat"`) || !strings.Contains(rec.Body.String(), `"person_connect"`) {
		t.Fatalf("joined %d %s", rec.Code, rec.Body)
	}
	again := httptest.NewRecorder()
	w.h.ServeHTTP(again, httptest.NewRequest("POST", join, strings.NewReader(`{"token":"`+token+`"}`)))
	if again.Code != 410 || !strings.Contains(again.Body.String(), "Invite expired or used.") {
		t.Fatalf("opened elsewhere: %d %s", again.Code, again.Body)
	}
	// Its own read: the Device, with its person levels, and its invite;
	// nothing else.
	guestGet := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Cookie", cookie)
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, r)
		return rec
	}
	if drawn := guestGet(own); drawn.Code != 200 || !strings.Contains(drawn.Body.String(), `"person_connect"`) ||
		!strings.Contains(drawn.Body.String(), `"id":"`+id+`"`) || !strings.Contains(drawn.Body.String(), `"name":"Pat"`) ||
		strings.Contains(drawn.Body.String(), "public_key") {
		t.Fatalf("the guest's read %d %s", drawn.Code, drawn.Body)
	}
	if other := guestGet("/api/guests/inv_other"); other.Code != 404 {
		t.Fatalf("another invite read %d %s", other.Code, other.Body)
	}
	// Its channel, at its own invite and nowhere else, opens on the Device as
	// the guest. A member's channel route refuses it.
	if _, res, err := dial(t, srv, "/api/guests/inv_other/connect?viewerKey=key", http.Header{"Cookie": {cookie}}); err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("another invite's channel: %v %v", res, err)
	}
	if _, res, err := dial(t, srv, w.path("/devices/"+id+"/connect")+"?viewerKey=key", http.Header{"Cookie": {cookie}}); err == nil || res == nil || res.StatusCode != 401 {
		t.Fatalf("a member's channel route, as a guest: %v %v", res, err)
	}
	g, _, err := dial(t, srv, own+"/connect?viewerKey=key", http.Header{"Cookie": {cookie}})
	if err != nil {
		t.Fatal(err)
	}
	defer g.CloseNow()
	if opened := d.next("channel.open"); opened.Params["who"] != "Pat (guest)" || opened.Params["user_id"] != invite {
		t.Fatalf("the guest's channel opened as %v", opened.Params)
	}
	// Every route outside /api/guests refuses a guest's Connection.
	for _, path := range []string{"/devices?id=" + id, "/devices/" + id + "/invites", "/members", "/segments", "/sessions", "/devices/mch_other/invites"} {
		if console := guestGet(w.path(path)); console.Code != 401 {
			t.Fatalf("a guest read %s: %d %s", path, console.Code, console.Body)
		}
	}

	// Remove ends it, and the guest's Connection with it. Any member but a
	// Limited one removes a guest's, whoever made it.
	w.exec("UPDATE users SET role='limited' WHERE id=?", w.member)
	w.want(403, "", w.member, "DELETE", w.path("/devices/"+id+"/invites/"+made["id"].(string)), nil)
	w.exec("UPDATE users SET role='operator' WHERE id=?", w.member)
	w.want(204, "", w.member, "DELETE", w.path("/devices/"+id+"/invites/"+made["id"].(string)), nil)
	if ended := guestGet(own); ended.Code != 410 {
		t.Fatalf("an ended invite: %d %s", ended.Code, ended.Body)
	}
}

func TestAHostileDaemon(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	// A null result is an empty one, and answering twice jams nothing.
	v, _, err := w.viewer(srv, w.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	open := d.next("channel.open")
	answer := map[string]any{"jsonrpc": "2.0", "id": *open.ID, "result": nil}
	d.say(answer)
	d.say(answer)
	if ok := readText(t, v); ok.Method != "channel.open.ok" {
		t.Fatalf("the viewer was told %+v", ok)
	}
	// A viewer that stops reading is closed once too much waits for it, and
	// what waits is let go; the Device and the app server carry on.
	channel := open.Params["channel_id"].(string)
	big := make([]byte, 4<<20)
	header := append(append([]byte("VSF1"), byte(len(channel))), channel...)
	for range 40 {
		if err := d.write(websocket.MessageBinary, append(header, big...)); err != nil {
			t.Fatal(err)
		}
	}
	d.write(websocket.MessageText, []byte("ping"))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		_, b, err := d.read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) == "pong" {
			break
		}
	}
}

func TestASessionCannotCallItselfInstalled(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"segment_id": w.segment(), "policy_id": w.policy()})["code"]
	pub, priv, _ := deviceKey()
	id := w.want(200, "", "", "POST", "/api/daemon", map[string]any{
		"code": code, "hostname": "desk", "os": "linux", "arch": "amd64", "publicKey": b64.EncodeToString(pub),
	})["deviceId"].(string)
	// A temporary code is spent: the second join finds it gone.
	w.want(404, "Join code not found.", "", "POST", "/api/daemon", map[string]any{
		"code": code, "hostname": "desk", "os": "linux", "arch": "amd64", "publicKey": b64.EncodeToString(pub),
	})
	d, _, err := connectDaemon(t, srv, id, priv)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	var installed int
	w.db.QueryRow("SELECT installed FROM devices WHERE id=?", id).Scan(&installed)
	if installed != 0 {
		t.Fatal("a session's own say made it installed")
	}
}

func TestAMemberIsInvitedToADevice(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(w.h)
	defer srv.Close()
	id, key := w.joined(srv)
	d, _, err := connectDaemon(t, srv, id, key)
	if err != nil {
		t.Fatal(err)
	}
	d.next("policy.set")
	v, _, err := w.viewer(srv, w.owner, id)
	if err != nil {
		t.Fatal(err)
	}
	open := d.next("channel.open")
	d.say(map[string]any{"jsonrpc": "2.0", "id": *open.ID, "result": map[string]any{}})
	readText(t, v)
	// New members are given every Segment; this one has had theirs taken away.
	w.exec("DELETE FROM segment_memberships WHERE user_id=?", w.member)
	_, out := w.as(w.owner, "GET", w.path("/members?invitable_to="+id), nil)
	if list := out["members"].([]any); len(list) != 1 || list[0].(map[string]any)["user_id"] != w.member || list[0].(map[string]any)["role"] != nil {
		t.Fatalf("the picker offers %v", out)
	}
	w.want(201, "", w.owner, "POST", w.path("/devices/"+id+"/invites"), map[string]any{"user_id": w.member})
	// Reaching it by the invite now, they are offered no more.
	w.want(409, "Membership already exists.", w.owner, "POST", w.path("/devices/"+id+"/invites"), map[string]any{"user_id": w.member})
	// The member declines: they end their own invite, and are offered again.
	_, mine := w.as(w.member, "GET", w.path("/devices/"+id+"/invites?ended_at=&user_id="+w.member), nil)
	list := mine["invites"].([]any)
	if len(list) != 1 {
		t.Fatalf("the member reads their invites as %v", mine)
	}
	w.want(204, "", w.member, "DELETE", w.path("/devices/"+id+"/invites/"+list[0].(map[string]any)["id"].(string)), nil)
	w.want(201, "", w.owner, "POST", w.path("/devices/"+id+"/invites"), map[string]any{"user_id": w.member})
}
