package routes

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/data"
)

// routedTarget is where an Appliance answers, as a write gives it.
type routedTarget struct {
	route, address, protocol string
	port                     int64
}

// routedFrom reads a target out of b, on top of what the Device already has.
func routedFrom(b common.Body, had routedTarget) (routedTarget, error) {
	t := had
	var err error
	if b.Has("route_id") {
		if t.route, err = b.MustText("route_id", 40); err != nil {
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
		return t, common.MustBe("protocol", common.OneOf("ssh", "web"))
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

// checkRoute is whether c may send t through its Device: one c reaches, with
// the software on it, on a Policy whose Route Appliances is not Off. The Device
// holds the same level and checks it again as each channel opens, Prompt asking
// the person at it.
func (m *Devices) checkRoute(ctx context.Context, c *common.Caller, t routedTarget) (*common.Row, error) {
	route, err := c.Reached(ctx, m.DB, t.route, true, false)
	if err != nil {
		return nil, err
	}
	installed, _ := route.Get("installed")
	carried, _ := route.String("protocol")
	if installed == nil || installed == int64(0) || installed == false || carried != "" {
		return nil, common.Requires("route_id", "an installed Device")
	}
	routes, err := data.DeviceRoutes(ctx, m.DB, t.route)
	if err != nil {
		return nil, err
	}
	if !routes {
		return nil, common.PolicyForbids("route", "off")
	}
	return route, nil
}

// addRouted is adding an Appliance. It starts in the Segment of the Device
// carrying it, nobody's own, on the Policy named, one the caller is given, or
// else on the carrying Device's, and is an ordinary row from then on.
func (m *Devices) addRouted(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	c, err := common.Require(ctx, m.DB, r, common.Power)
	if err != nil {
		return err
	}
	b, err := common.ParseBody(common.From(ctx).Body)
	if err != nil {
		return err
	}
	name, err := b.MustText("name", 120)
	if err != nil {
		return err
	}
	for _, field := range []string{"route_id", "address", "protocol"} {
		if !b.Has(field) {
			return common.Required(field)
		}
	}
	t, err := routedFrom(b, routedTarget{})
	if err != nil {
		return err
	}
	route, err := m.checkRoute(ctx, c, t)
	if err != nil {
		return err
	}
	id := common.NewID("mch")
	segment, _ := route.Get("segment_id")
	policy, _ := route.Get("policy_id")
	named, _, err := common.Ref(ctx, m.DB, b, "policy_id", common.Optional)
	if err != nil {
		return err
	}
	if named != nil {
		if err := c.MayAssign(ctx, m.DB, *named); err != nil {
			return err
		}
		policy = *named
	}
	err = data.DeviceRoutedCreate(ctx, m.DB, data.DeviceRoutedNew{
		ID: id, Name: name, Route: t.route, Address: t.address, Port: t.port, Protocol: t.protocol,
		Segment: segment, Policy: policy, CreatedAt: common.Now(),
	})
	if err := common.Unique(err, "Device name"); err != nil {
		return err
	}
	m.Hub.Settle(ctx, id)
	return common.JSON(w, http.StatusCreated, map[string]any{"id": id})
}

// changeRouted is a write to where an Appliance answers, put on p.
func (m *Devices) changeRouted(ctx context.Context, c *common.Caller, row *common.Row, b common.Body, p *common.Patch) error {
	var had routedTarget
	had.route, _ = row.String("route_id")
	had.address, _ = row.String("address")
	had.protocol, _ = row.String("protocol")
	if v, _ := row.Get("port"); v != nil {
		had.port, _ = v.(int64)
	}
	if had.protocol == "" {
		return common.InState("Device", "not an Appliance")
	}
	t, err := routedFrom(b, had)
	if err != nil {
		return err
	}
	if _, err := m.checkRoute(ctx, c, t); err != nil {
		return err
	}
	p.Put("route_id", t.route)
	// What the Policy held for it is, is the carrying Device's to say: one
	// carried by another holds nothing yet.
	if t.route != had.route {
		p.Put("policy_hash", nil)
	}
	p.Put("address", t.address)
	p.Put("hostname", t.address)
	p.Put("port", t.port)
	p.Put("protocol", t.protocol)
	return nil
}
