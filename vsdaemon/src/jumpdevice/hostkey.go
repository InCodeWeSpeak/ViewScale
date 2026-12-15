package jumpdevice

// ---- the host key ---- The SSH host key or RDP certificate a Jump Device's
// host showed when somebody trusted it, kept on this Device beside the Jump
// Device's config.json. A host showing any other is refused until somebody
// trusts that one: the first time too, as nothing is trusted unasked.

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsdaemon/src/wire"
	"golang.org/x/crypto/ssh"
)

// HostKeyFile is the file in a Jump Device's folder that holds its host key.
const HostKeyFile = "host-key.json"

// pinned is host-key.json: the key, and the address and port it was trusted
// at. One trusted at another address or port is no longer the host's.
type pinned struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	Key     string `json:"key"`
	At      int64  `json:"at"`
}

// checkHostKey is whether received, the key t's host showed, may be
// connected to: the one kept in t.Pin, or the one the person trusted this
// time (t.HostKey), which is then kept. Otherwise a host_key refusal, naming
// what was received and what is kept.
func checkHostKey(peer string, t Target, received string) error {
	var kept pinned
	if store.ReadJSON(t.Pin, &kept) != nil || kept.Address != t.Address || kept.Port != t.Port {
		kept = pinned{}
	}
	if kept.Key == received {
		return nil
	}
	if t.HostKey == received {
		raw, _ := json.MarshalIndent(pinned{Address: t.Address, Port: t.Port, Key: received, At: time.Now().Unix()}, "", "  ")
		if err := store.Replace(t.Pin, raw); err != nil {
			return wire.Failed(wire.CodeFailed, peer+" host key", err.Error())
		}
		return nil
	}
	return wire.HostKey(peer, received, kept.Key)
}

// sshHostKey is an SSH host key as it is shown and kept: its type and its
// SHA-256, as ssh-keygen -l says it.
func sshHostKey(key ssh.PublicKey) string { return key.Type() + " " + ssh.FingerprintSHA256(key) }

// rdpHostKey is the certificate an RDP host showed, said as an SSH key is:
// its key's algorithm and the certificate's SHA-256.
func rdpHostKey(state tls.ConnectionState) string {
	if len(state.PeerCertificates) == 0 {
		return ""
	}
	c := state.PeerCertificates[0]
	sum := sha256.Sum256(c.Raw)
	return c.PublicKeyAlgorithm.String() + " SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}
