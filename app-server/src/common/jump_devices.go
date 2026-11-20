package common

import (
	"context"
	"crypto/sha256"
	"encoding/json"
)

// Protocols are how a Jump Device is reached, with the port each answers on
// unless told otherwise. The schema has room for what is still to be built.
var Protocols = map[string]int64{"ssh": 22, "web": 443}

// jumpDevice is one Jump Device as the Device carrying it holds it: its
// Policy is offered under its hash, and taken or kept by the carrying
// Device's Policy updates switch, as the Device's own Policy is.
type jumpDevice struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Address  string            `json:"address"`
	Port     int64             `json:"port"`
	Protocol string            `json:"protocol"`
	Policy   map[string]string `json:"policy"`
	Hash     string            `json:"hash"`
}

// jumpDevicesOf is every live Jump Device this Device carries.
func (h *Hub) jumpDevicesOf(ctx context.Context, deviceID string) ([]jumpDevice, error) {
	rows, err := Rows(ctx, h.db, `SELECT devices.id,devices.name,devices.address,devices.port,devices.protocol,devices.policy_id
		FROM devices WHERE devices.jump_server_id=? AND devices.archived_at IS NULL ORDER BY devices.id`, deviceID)
	if err != nil {
		return nil, err
	}
	held := []jumpDevice{}
	for _, row := range rows {
		var d jumpDevice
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
		if offer.Hash != nil {
			d.Hash = *offer.Hash
		}
		held = append(held, d)
	}
	return held, nil
}

// sendJumpDevices tells the Device what it carries now, where that differs from
// what it was last told on this socket, or always when again is set.
func (h *Hub) sendJumpDevices(ctx context.Context, d *daemon, deviceID string, again bool) error {
	held, err := h.jumpDevicesOf(ctx, deviceID)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(held)
	sum := sha256.Sum256(b)
	d.mu.Lock()
	same := d.jumpDevices == string(sum[:]) && !again
	d.mu.Unlock()
	if !same && d.send(notification("jump_devices.set", map[string]any{"devices": held})) == nil {
		d.mu.Lock()
		d.jumpDevices = string(sum[:])
		d.mu.Unlock()
	}
	return nil
}

// jumpDevicesState is what the carrying Device found at each port. Only what it
// carries is written, and only what changed: one that answered and was
// offline comes online, one that did not and was online goes offline.
func (m *Device) jumpDevicesState(ctx context.Context, p map[string]any) error {
	now := Now()
	for key, q := range map[string]string{
		"online":  "UPDATE devices SET online_since=? WHERE id=? AND jump_server_id=? AND archived_at IS NULL AND (online_since IS NULL OR online_since<COALESCE(offline_since,0))",
		"offline": "UPDATE devices SET offline_since=? WHERE id=? AND jump_server_id=? AND archived_at IS NULL AND online_since>=COALESCE(offline_since,0)",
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

// jumpDevicesHeld writes the hash of the Policy the Device holds for each
// Jump Device it carries, as it says it: only for one it carries, and only what
// changed.
func (m *Device) jumpDevicesHeld(ctx context.Context, p map[string]any) error {
	held, _ := p["jump_devices"].(map[string]any)
	for id, v := range held {
		hash, _ := v.(string)
		if _, err := m.hub.db.ExecContext(ctx, "UPDATE devices SET policy_hash=? WHERE id=? AND jump_server_id=? AND archived_at IS NULL AND policy_hash IS NOT ?",
			orNil(hash), id, m.id, orNil(hash)); err != nil {
			return err
		}
	}
	return nil
}
