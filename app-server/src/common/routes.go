package common

import (
	"context"
	"crypto/sha256"
	"encoding/json"
)

// Protocols are how an Appliance is reached, with the port each answers on
// unless told otherwise. The schema has room for what is still to be built.
var Protocols = map[string]int64{"ssh": 22, "web": 443}

// routedDevice is one Appliance as the Device carrying it holds it.
type routedDevice struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Address  string            `json:"address"`
	Port     int64             `json:"port"`
	Protocol string            `json:"protocol"`
	Policy   map[string]string `json:"policy"`
}

// routedOf is every live Appliance this Device carries.
func (h *Hub) routedOf(ctx context.Context, deviceID string) ([]routedDevice, error) {
	rows, err := Rows(ctx, h.db, `SELECT devices.id,devices.name,devices.address,devices.port,devices.protocol,devices.policy_id
		FROM devices WHERE devices.route_id=? AND devices.archived_at IS NULL ORDER BY devices.id`, deviceID)
	if err != nil {
		return nil, err
	}
	held := []routedDevice{}
	for _, row := range rows {
		var d routedDevice
		d.ID, _ = row.String("id")
		d.Name, _ = row.String("name")
		d.Address, _ = row.String("address")
		d.Protocol, _ = row.String("protocol")
		if v, _ := row.Get("port"); v != nil {
			d.Port, _ = v.(int64)
		}
		policyID, _ := row.String("policy_id")
		offer, err := OfferFor(ctx, h.db, policyID, "")
		if err != nil {
			return nil, err
		}
		d.Policy = offer.Policy
		held = append(held, d)
	}
	return held, nil
}

// sendRouted tells the Device what it carries now, where that differs from
// what it was last told on this socket.
func (h *Hub) sendRouted(ctx context.Context, d *daemon, deviceID string) error {
	held, err := h.routedOf(ctx, deviceID)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(held)
	sum := sha256.Sum256(b)
	d.mu.Lock()
	same := d.routed == string(sum[:])
	d.mu.Unlock()
	if !same && d.send(notification("routed.set", map[string]any{"devices": held})) == nil {
		d.mu.Lock()
		d.routed = string(sum[:])
		d.mu.Unlock()
	}
	return nil
}

// routedState is what the carrying Device found at each port. Only what it
// carries is written, and only what changed: one that answered and was
// offline comes online, one that did not and was online goes offline.
func (m *Device) routedState(ctx context.Context, p map[string]any) error {
	now := Now()
	for key, q := range map[string]string{
		"online":  "UPDATE devices SET online_since=? WHERE id=? AND route_id=? AND archived_at IS NULL AND (online_since IS NULL OR online_since<COALESCE(offline_since,0))",
		"offline": "UPDATE devices SET offline_since=? WHERE id=? AND route_id=? AND archived_at IS NULL AND online_since>=COALESCE(offline_since,0)",
	} {
		ids, _ := p[key].([]any)
		for _, id := range ids {
			if _, err := m.hub.db.ExecContext(ctx, q, now, id, m.id); err != nil {
				return err
			}
		}
	}
	return nil
}
