package ws_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/tests/viewer"
	"net"
	"net/http"
	"testing"
	"time"
)

// appServerAnswering upgrades one connection and then says what say says, frame by
// frame, as an app server would: unmasked, each one whole.
func appServerAnswering(t *testing.T, say func(frame func(op byte, body []byte) error)) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		request, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			return
		}
		sum := sha1.Sum([]byte(request.Header.Get("Sec-WebSocket-Key") + ws.Magic))
		conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n"))
		say(func(op byte, body []byte) error {
			head := []byte{0x80 | op, byte(len(body))}
			if len(body) > 125 {
				head = []byte{0x80 | op, 126, byte(len(body) >> 8), byte(len(body))}
			}
			_, err := conn.Write(append(head, body...))
			return err
		})
		time.Sleep(time.Second)
	}()
	return "ws://" + listener.Addr().String() + "/connect"
}

// A peer that sends frame after frame and never says the channel opened holds
// the open no longer than its one deadline, however often it sends.
func TestOpenChannelOneDeadline(t *testing.T) {
	address := appServerAnswering(t, func(frame func(byte, []byte) error) {
		for frame(ws.OpBinary, []byte("x")) == nil {
			time.Sleep(20 * time.Millisecond)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	began := time.Now()
	if _, err := viewer.OpenChannel(ctx, address, http.Header{}, lanes.NewAllowance()); err == nil {
		t.Fatal("opened without the word")
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the open was held %s", took)
	}
}

// What arrives before the word is kept up to its cap, and the rest dropped.
func TestOpenChannelEarlyCapped(t *testing.T) {
	device, _ := ecdh.X25519().GenerateKey(rand.Reader)
	address := appServerAnswering(t, func(frame func(byte, []byte) error) {
		for range viewer.EarlyFrames + 10 {
			frame(ws.OpBinary, []byte("early"))
		}
		said, _ := json.Marshal(map[string]any{"method": "channel.open.ok", "params": map[string]any{
			"channelId": "ch_1", "sealed": true, "deviceKey": wire.B64.EncodeToString(device.PublicKey().Bytes())}})
		frame(ws.OpText, said)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch, err := viewer.OpenChannel(ctx, address, http.Header{}, lanes.NewAllowance())
	if err != nil {
		t.Fatal(err)
	}
	defer ch.Close()
	if len(ch.Early) != viewer.EarlyFrames {
		t.Fatalf("kept %d early frames, want %d", len(ch.Early), viewer.EarlyFrames)
	}
}
