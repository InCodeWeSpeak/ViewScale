package device_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/device"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
)

// A Device hears only the app server whose key it holds: a message not
// sealed for the socket, or one sealed for it read a second time, ends the
// socket, and the Device dials again. No clock is read.
func TestHearsOnlyTheAppServer(t *testing.T) {
	a := newAppServer(t)
	runDaemon(t, a, device.Installed)
	c := a.connection(t)
	a.next(t, "policy.state")

	c.writeRaw(ws.OpText, []byte(`{"jsonrpc":"2.0","id":3,"method":"policy.set","params":{}}`))
	c = a.connection(t)
	a.next(t, "policy.state")

	c.request(4, "policy.set", wire.PolicySetParams{Hash: "h", Policy: wire.PolicyForDevice{}})
	a.next(t, "answer")
	c.mu.Lock()
	last := c.last
	c.mu.Unlock()
	c.writeRaw(ws.OpText, last)
	a.connection(t)
}

// A Device holding another app server's key never takes a socket.
func TestAnotherServerKeyTakesNothing(t *testing.T) {
	a := newAppServer(t)
	other, _ := ecdh.X25519().GenerateKey(rand.Reader)
	runDaemonHolding(t, a, device.Installed, func(*fakeServices) {}, base64.StdEncoding.EncodeToString(other.PublicKey().Bytes()))
	waitFor(t, "a second dial", func() bool { return a.dialled() >= 2 })
	select {
	case m := <-a.heard:
		t.Fatalf("heard %s", m.Method)
	case <-time.After(200 * time.Millisecond):
	}
}
