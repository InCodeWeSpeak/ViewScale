package device_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"testing"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/direct"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/lanes"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/seal"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/uplink"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// socketOnly is a Device that does nothing with the socket but hear it open.
type socketOnly struct{ opened chan struct{} }

func (s socketOnly) Status(string) {}
func (s socketOnly) Opened(context.Context) bool {
	s.opened <- struct{}{}
	return false
}
func (socketOnly) Message(wire.Envelope) {}
func (socketOnly) Frame([]byte)          {}
func (socketOnly) Dropped()              {}
func (socketOnly) Removed()              {}
func (socketOnly) Watch()                {}

// Two channels on the one socket keep their own queues and allowances: a file
// on its way out on one holds up nothing said on the other, which reaches the
// app server while most of the file is still to come.
func TestBulkOnOneChannelHoldsUpNoOther(t *testing.T) {
	a := newAppServer(t)
	a.frames = make(chan []byte, 4)
	opened := make(chan struct{}, 1)
	up := uplink.New(a.url(), "/connect", &testHandshake{server: a.public}, socketOnly{opened})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go up.Run(ctx)
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("the socket never opened")
	}
	channel := func(id string) *lanes.Lanes {
		l := lanes.NewLanes(func(b []byte) ([]byte, error) { return b, nil },
			func(sealed []byte, bulk bool) error { return up.Frame(wire.FrameEncode(id, sealed), bulk) },
			func() *direct.Direct { return nil }, lanes.NewAllowance())
		t.Cleanup(l.Close)
		return l
	}
	file, talk := channel("file"), channel("talk")

	const parts = 400
	go func() {
		part := make([]byte, 64<<10)
		for i := 0; i < parts; i++ {
			if file.Bulk(part) != nil {
				return
			}
		}
	}()
	fileParts, said := 0, false
	deadline := time.After(30 * time.Second)
	for !said {
		select {
		case payload := <-a.frames:
			id, _, ok := wire.FrameDecode(payload)
			if !ok {
				t.Fatal("a frame did not decode")
			}
			switch id {
			case "file":
				fileParts++
				if fileParts == 10 {
					go talk.Say("chat.said", map[string]string{"text": "hi"})
				}
				// The app server reads slowly, so the file backs up behind it.
				time.Sleep(5 * time.Millisecond)
			case "talk":
				said = true
			}
		case <-deadline:
			t.Fatalf("the other channel's message never arrived; %d parts of the file did", fileParts)
		}
	}
	t.Logf("the message arrived after %d of %d parts of the file", fileParts, parts)
	// What the kernel holds for the socket either side is all it waits behind.
	if fileParts > 150 {
		t.Fatalf("the other channel's message waited behind %d of %d parts of the file", fileParts, parts)
	}
}

// testHandshake seals a socket as the daemon does, as the Device the fake
// app server expects: an all-zero seed, id dev_test.
type testHandshake struct {
	server string
	once   *ecdh.PrivateKey
}

func (h *testHandshake) Start(context.Context) (http.Header, error) {
	h.once, _ = ecdh.X25519().GenerateKey(rand.Reader)
	header := http.Header{}
	header.Set("X-Device-Key", wire.B64.EncodeToString(h.once.PublicKey().Bytes()))
	return header, nil
}

func (h *testHandshake) Finish(header http.Header) (*seal.Socket, []byte, error) {
	me, _ := store.IdentityFrom(make([]byte, 32))
	server, _ := base64.StdEncoding.DecodeString(h.server)
	serverOnce, err := wire.B64.DecodeString(header.Get("X-ViewScale-Key"))
	if err != nil {
		return nil, nil, err
	}
	keys, err := seal.DeviceSocket(me.Key, h.once, server, serverOnce, "dev_test")
	if err != nil {
		return nil, nil, err
	}
	hello, err := wire.Notify("device.hello", wire.HelloParams{})
	return keys, hello, err
}
