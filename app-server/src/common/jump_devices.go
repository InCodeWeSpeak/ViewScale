package common

import (
	"context"
	"crypto/sha256"
	"encoding/json"
)

// Protocols are how a Jump Device is reached, with the port each answers on
// unless told otherwise.
var Protocols = map[string]int64{"ssh": 22, "web": 443, "rdp": 3389}

// jumpDevice is one Web, SSH or RDP connection as the Device carrying it
// holds it, under the connection's id, with its Device's Policy: offered
// under its hash, and taken or kept by the carrying Device's Policy updates
// switch, as the Device's own Policy is. Its name is the Device's, and the
// connection's beside it where the Device has more than one.
type jumpDevice struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Address  string            `json:"address"`
	Port     int64             `json:"port"`
	Protocol string            `json:"protocol"`
	Policy   map[string]string `json:"policy"`
	Hash     string            `json:"hash"`
}

// jumpDevicesOf is every connection this Device carries.
func (h *Hub) jumpDevicesOf(ctx context.Context, deviceID string) ([]jumpDevice, error) {
	rows, err := Rows(ctx, h.db, `SELECT device_connections.id,
		devices.name||CASE WHEN (SELECT COUNT(*) FROM device_connections AS siblings WHERE siblings.device_id=devices.id)>1
			THEN ' '||device_connections.name ELSE '' END AS name,
		device_connections.address,device_connections.port,device_connections.protocol,devices.policy_id
		FROM device_connections JOIN devices ON devices.id=device_connections.device_id
		WHERE device_connections.jump_server_id=? ORDER BY device_connections.id`, deviceID)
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
// offline comes online, one that did not and was online goes offline. The
// Devices of those that changed are worked out again from them; a report
// where nothing changed writes nothing.
func (m *Device) jumpDevicesState(ctx context.Context, p map[string]any) error {
	now := Now()
	var flipped []any
	for key, q := range map[string]string{
		"online":  "UPDATE device_connections SET online_since=? WHERE id=? AND jump_server_id=? AND (online_since IS NULL OR online_since<COALESCE(offline_since,0))",
		"offline": "UPDATE device_connections SET offline_since=? WHERE id=? AND jump_server_id=? AND online_since>=COALESCE(offline_since,0)",
	} {
		ids, _ := p[key].([]any)
		for _, id := range ids {
			res, err := m.hub.db.ExecContext(ctx, q, now, id, m.id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				flipped = append(flipped, id)
			}
		}
	}
	// Nothing that answered as before writes anything, here or on its Device.
	if len(flipped) == 0 {
		return nil
	}
	return DevicesSeen(ctx, m.hub.db, "devices.id IN (SELECT device_connections.device_id FROM device_connections WHERE device_connections.id IN ("+Placeholders(len(flipped))+"))", flipped...)
}

// DevicesSeen works out online_since and offline_since of the Devices where
// holds, from their connections': online while any connection is, since the
// last of those came online, and offline since the last went offline, which
// while one is online is never later than that. Online reads them as it
// reads a connection's.
func DevicesSeen(ctx context.Context, db Querier, where string, args ...any) error {
	const up = `EXISTS (SELECT 1 FROM device_connections WHERE device_connections.device_id=devices.id
		AND device_connections.online_since>=COALESCE(device_connections.offline_since,0))`
	const lastUp = `(SELECT MAX(device_connections.online_since) FROM device_connections WHERE device_connections.device_id=devices.id
		AND device_connections.online_since>=COALESCE(device_connections.offline_since,0))`
	const lastOn = `(SELECT MAX(device_connections.online_since) FROM device_connections WHERE device_connections.device_id=devices.id)`
	const lastOff = `(SELECT MAX(device_connections.offline_since) FROM device_connections WHERE device_connections.device_id=devices.id)`
	_, err := db.ExecContext(ctx, `UPDATE devices SET
		online_since=CASE WHEN `+up+` THEN `+lastUp+` ELSE `+lastOn+` END,
		offline_since=CASE WHEN `+up+` THEN MIN(`+lastOff+`,`+lastUp+`) ELSE `+lastOff+` END
		WHERE `+where, args...)
	return err
}

// jumpDevicesHeld writes the hash of the Policy the Device holds for each
// Jump Device it carries, as it says it: only for one it carries, and only what
// changed.
func (m *Device) jumpDevicesHeld(ctx context.Context, p map[string]any) error {
	held, _ := p["jump_devices"].(map[string]any)
	for id, v := range held {
		hash, _ := v.(string)
		if _, err := m.hub.db.ExecContext(ctx, "UPDATE device_connections SET policy_hash=? WHERE id=? AND jump_server_id=? AND policy_hash IS NOT ?",
			orNil(hash), id, m.id, orNil(hash)); err != nil {
			return err
		}
	}
	return nil
}
