package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// jumpTarget is where a Jump Device answers, as a write gives it.
type jumpTarget struct {
	jumpServer, address, protocol, path string
	port                                int64
}

// jumpTargetFrom reads a target out of b, on top of what the Device already has.
func jumpTargetFrom(b common.Body, had jumpTarget) (jumpTarget, error) {
	t := had
	var err error
	if b.Has("jump_server_id") {
		if t.jumpServer, err = b.MustText("jump_server_id", 40); err != nil {
			return t, err
		}
	}
	if b.Has("address") {
		if t.address, err = b.MustText("address", 255); err != nil {
			return t, err
		}
	}
	if b.Has("protocol") {
		if t.protocol, err = b.MustText("protocol", 10); err != nil {
			return t, err
		}
	}
	first, known := common.Protocols[t.protocol]
	if !known {
		return t, common.MustBe("protocol", common.OneOf("ssh", "http", "https", "rdp"))
	}
	if b.Has("path") {
		if t.path, _, err = b.Text("path", 2000, false); err != nil {
			return t, err
		}
		if t.path != "" && !strings.HasPrefix(t.path, "/") {
			return t, common.MustBe("path", "empty or start with /")
		}
	}
	// Only a Web page opens at a path.
	if t.protocol != "http" && t.protocol != "https" {
		t.path = ""
	}
	switch v := b["port"].(type) {
	case nil:
		if t.port == 0 || (b.Has("protocol") && !b.Has("port")) {
			t.port = first
		}
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return t, common.MustBe("port", "a number")
		}
		t.port = n
	default:
		return t, common.MustBe("port", "a number")
	}
	if t.port < 1 || t.port > 65535 {
		return t, common.MustBe("port", common.Between(1, 65535))
	}
	return t, nil
}

// checkJumpServer is whether c may send t through its Device: one c reaches, with
// the software installed on it, on a Policy whose Jump Server is not Off. The
// Device holds the same level and checks it again as each channel opens,
// Prompt asking the person at it.
func (m *Devices) checkJumpServer(ctx context.Context, c *common.Caller, t jumpTarget) (*common.Row, error) {
	jumpServer, err := c.Reached(ctx, m.DB, t.jumpServer, false)
	if err != nil {
		return nil, err
	}
	if installed, _ := jumpServer.Get("installed"); installed != int64(1) {
		return nil, common.Requires("jump_server_id", "an installed Device")
	}
	isJumpServer, err := data.DeviceIsJumpServer(ctx, m.DB, t.jumpServer)
	if err != nil {
		return nil, err
	}
	if !isJumpServer {
		return nil, common.PolicyForbids("jump_server", "disabled")
	}
	return jumpServer, nil
}

// protocolNames name a connection until it is renamed.
var protocolNames = map[string]string{"http": "HTTP", "https": "HTTPS", "ssh": "SSH", "rdp": "RDP"}

// connectionName is the name a write gives a connection, or name when it
// gives none.
func connectionName(b common.Body, name string) (string, error) {
	if !b.Has("name") {
		return name, nil
	}
	return b.MustText("name", 60)
}

// addJumpDevice is adding a Jump Device: a Device with one HTTP, HTTPS, SSH or RDP
// connection, named for its protocol. It starts in the Segment named, one the
// caller is let into, or else in the Segment of the Device carrying it,
// nobody's own, on the Policy named, one the caller is given, or else on the
// carrying Device's, and is an ordinary row from then on.
func (m *Devices) addJumpDevice(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Power)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body, "name", "jump_server_id", "address", "protocol", "path", "port", "segment_id", "policy_id")
	if err != nil {
		return err
	}
	name, err := b.MustText("name", 120)
	if err != nil {
		return err
	}
	for _, field := range []string{"jump_server_id", "address", "protocol"} {
		if !b.Has(field) {
			return common.Required(field)
		}
	}
	t, err := jumpTargetFrom(b, jumpTarget{})
	if err != nil {
		return err
	}
	jumpServer, err := m.checkJumpServer(ctx, c, t)
	if err != nil {
		return err
	}
	id := common.NewID("mch")
	segment, _ := jumpServer.Get("segment_id")
	in, _, err := common.Ref(ctx, m.DB, b, "segment_id", common.Optional)
	if err != nil {
		return err
	}
	if in != nil {
		ok, err := c.InSegment(ctx, m.DB, *in)
		if err != nil {
			return err
		}
		if !ok {
			return common.NotFound("Segment")
		}
		segment = *in
	}
	policy, _ := jumpServer.Get("policy_id")
	named, _, err := common.Ref(ctx, m.DB, b, "policy_id", common.Optional)
	if err != nil {
		return err
	}
	if named != nil {
		policy = *named
	}
	// The Policy it gets, named or its Jump Server's, is one the caller may
	// put on a Device.
	if pid, _ := policy.(string); pid != "" {
		if err := c.MayAssign(ctx, m.DB, pid); err != nil {
			return err
		}
	}
	now := common.Now()
	err = data.DeviceJumpDeviceCreate(ctx, m.DB, data.DeviceJumpDeviceNew{
		ID: id, Name: name, Segment: segment, Policy: policy, CreatedAt: now,
		First: data.DeviceConnectionNew{ID: common.NewID("con"), DeviceID: id, Name: protocolNames[t.protocol], Protocol: t.protocol,
			Address: t.address, Port: t.port, Path: t.path, JumpServer: t.jumpServer, CreatedAt: now},
	})
	if err := common.Unique(err, "Device name"); err != nil {
		return err
	}
	m.Hub.Settle(ctx, id)
	return common.JSON(w, http.StatusCreated, map[string]any{"id": id})
}

// connections is POST /api/devices/:id/connections: an HTTP, HTTPS, SSH or RDP
// connection added to the Device, a Power User's and up, through a Jump
// Server they may send it through. A Device has one daemon at most, its
// own, so a daemon is never added here.
func (m *Devices) connections(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPost {
		return common.NotAllowed()
	}
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Power)
	if err != nil {
		return err
	}
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), false)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body, "name", "jump_server_id", "address", "protocol", "path", "port")
	if err != nil {
		return err
	}
	for _, field := range []string{"jump_server_id", "address", "protocol"} {
		if !b.Has(field) {
			return common.Required(field)
		}
	}
	t, err := jumpTargetFrom(b, jumpTarget{})
	if err != nil {
		return err
	}
	if _, err := m.checkJumpServer(ctx, c, t); err != nil {
		return err
	}
	name, err := connectionName(b, protocolNames[t.protocol])
	if err != nil {
		return err
	}
	deviceID, _ := row.String("id")
	id := common.NewID("con")
	err = data.DeviceConnectionCreate(ctx, m.DB, data.DeviceConnectionNew{ID: id, DeviceID: deviceID, Name: name, Protocol: t.protocol,
		Address: t.address, Port: t.port, Path: t.path, JumpServer: t.jumpServer, CreatedAt: common.Now()})
	if err != nil {
		return err
	}
	m.Hub.Settle(ctx, deviceID, t.jumpServer)
	return common.JSON(w, http.StatusCreated, map[string]any{"id": id})
}

// connection is PATCH or DELETE /api/devices/:id/connections/:id. A daemon
// takes a name alone: the rest is what it says about itself, and it goes
// with Remove on the Device. Deleting a Jump Device's last connection deletes
// the Device.
func (m *Devices) connection(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		return common.NotAllowed()
	}
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Power)
	if err != nil {
		return err
	}
	row, err := c.Reached(ctx, m.DB, r.PathValue("device"), false)
	if err != nil {
		return err
	}
	deviceID, _ := row.String("id")
	had, err := data.DeviceConnectionOf(ctx, m.DB, deviceID, r.PathValue("connection"))
	if err != nil {
		return err
	}
	if had == nil {
		return common.NotFound("Connection")
	}
	id, _ := had.String("id")
	protocol, _ := had.String("protocol")
	var before jumpTarget
	before.jumpServer, _ = had.String("jump_server_id")
	before.address, _ = had.String("address")
	before.path, _ = had.String("path")
	before.protocol = protocol
	if v, _ := had.Get("port"); v != nil {
		before.port, _ = v.(int64)
	}
	if r.Method == http.MethodDelete {
		if protocol == "daemon" {
			return common.InState("Connection", "a daemon")
		}
		if _, err := data.DeviceConnectionDelete(ctx, m.DB, deviceID, id); err != nil {
			return err
		}
		m.Hub.Settle(ctx, deviceID, before.jumpServer)
		return common.Empty(w)
	}
	b, err := common.ParseBody(common.From(ctx).Body, "name", "jump_server_id", "address", "protocol", "path", "port")
	if err != nil {
		return err
	}
	var p common.Patch
	name, err := connectionName(b, "")
	if err != nil {
		return err
	}
	if name != "" {
		p.Put("name", name)
	}
	moved := b.Has("jump_server_id") || b.Has("address") || b.Has("port") || b.Has("protocol") || b.Has("path")
	if moved && protocol == "daemon" {
		return common.CannotChange("jump_server_id, address, port, protocol or path", "on a daemon")
	}
	after := before
	if moved {
		if after, err = jumpTargetFrom(b, before); err != nil {
			return err
		}
		if _, err := m.checkJumpServer(ctx, c, after); err != nil {
			return err
		}
		p.Put("jump_server_id", after.jumpServer)
		p.Put("address", after.address)
		p.Put("port", after.port)
		p.Put("protocol", after.protocol)
		p.Put("path", orNull(after.path))
		// What the Policy held for it is, is the carrying Device's to say: one
		// carried by another holds nothing yet.
		if after.jumpServer != before.jumpServer {
			p.Put("policy_hash", nil)
		}
	}
	if len(p.Cols) == 0 {
		return common.Empty(w)
	}
	if err := data.DeviceConnectionUpdate(ctx, m.DB, id, p); err != nil {
		return err
	}
	m.Hub.Settle(ctx, deviceID, before.jumpServer, after.jumpServer)
	return common.Empty(w)
}
