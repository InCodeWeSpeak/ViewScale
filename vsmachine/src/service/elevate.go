package service

import (
	"encoding/json"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/store"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"os"
	"time"
)

// An elevated copy may run as a different administrator than the person who
// asked, so it cannot read that person's own store. The identity is handed to
// it in a short-lived file instead: the private key in the clear, written
// where only administrators can read it (ProtectAdopt) and deleted the moment
// it is read.
type AdoptData struct {
	Held             store.Config `json:"held"`
	DevicePrivateKey string       `json:"device_private_key"`
	Session          bool         `json:"session"`
	// Who asked to elevate, as the log names them, so the elevated session's
	// own log says who raised it.
	By string `json:"by,omitempty"`
}

// WriteAdopt puts a Device's identity in a hand-off file for the elevated
// copy, and returns its path.
func WriteAdopt(held store.Config, seed []byte, session bool, by string) (string, error) {
	held.DevicePrivateKey = ""
	if session {
		held.SessionID, held.ElevatedAt = currentSessionID(), time.Now().Unix()
	}
	raw, err := json.Marshal(AdoptData{Held: held, DevicePrivateKey: wire.B64.EncodeToString(seed), Session: session, By: by})
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(store.AdoptDir(), "vsadopt-*.json")
	if err != nil {
		return "", err
	}
	path := f.Name()
	_, werr := f.Write(raw)
	f.Close()
	if werr != nil {
		os.Remove(path)
		return "", werr
	}
	if err := store.ProtectAdopt(path); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// ReadAdopt reads a hand-off file and removes it, whatever happens: the
// private key is in the clear in it, so it does not outlive this one read.
func ReadAdopt(path string) (*AdoptData, []byte, error) {
	defer os.Remove(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return ParseAdopt(raw)
}

// ParseAdopt is a hand-off's identity and the private key it carries, however it
// arrived: in a file, or on a Linux session's own copy's standard input
// (detach_linux.go).
func ParseAdopt(raw []byte) (*AdoptData, []byte, error) {
	var data AdoptData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, nil, err
	}
	seed, err := wire.B64.DecodeString(data.DevicePrivateKey)
	if err != nil {
		return nil, nil, err
	}
	return &data, seed, nil
}
