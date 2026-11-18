package host

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/configfile"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// ConfigFile is the Device's one file in its folder: who it is and which app
// server it joined, written here, and the Policy it holds with its switches,
// which package policy writes into the same file.
const ConfigFile = configfile.Name

// Config is the part of config.json that says who this Device is.
type Config struct {
	DeviceID  string `json:"device_id"`
	AppServer string `json:"app_server"`
	// DevicePrivateKey is this Device's private key, protected where the
	// platform has a key store (protect), standard base64.
	DevicePrivateKey string `json:"device_private_key"`
	// ServerPublicKey is the public key of the app server this Device joined,
	// standard base64: an update is taken only from a manifest it signed.
	ServerPublicKey string `json:"server_public_key,omitempty"`
	// An elevated session: a temporary session running as SYSTEM, which goes
	// when somebody ends it, as opposed to a deliberate install for this
	// computer, which only uninstall removes.
	ElevatedSession bool `json:"elevated_session,omitempty"`
	// The Windows session it was elevated from, and when. It stays in that
	// session -- an RDP one included -- for as long as the session lasts, and
	// follows the console after it, as it does after a restart.
	SessionID  uint32 `json:"session_id,omitempty"`
	ElevatedAt int64  `json:"elevated_at,omitempty"`
}

// Store is one install's directory. A temporary session has none and keeps no
// key or Policy on disk; logs is the folder of its own its log is kept in.
type Store struct {
	Dir  string
	Logs string
}

func (s Store) Path(name string) string { return filepath.Join(s.Dir, name) }

// LogDir is where the log is written: beside config.json, or for a
// temporary session, its own folder.
func (s Store) LogDir() string {
	if s.Dir != "" {
		return s.Dir
	}
	return s.Logs
}

// SessionLogDir is a temporary session's folder, named by its Device. It holds
// the log alone, and outlives the session, so the person at the computer can
// read what happened in it.
func SessionLogDir(deviceID string) string {
	root := sessionRoot()
	if root == "" || deviceID == "" {
		return ""
	}
	return filepath.Join(root, deviceID)
}

func (s Store) Load() (*Config, []byte, error) {
	if s.Dir == "" {
		return nil, nil, errors.New("a session holds nothing on disk")
	}
	var held Config
	if err := configfile.Read(s.Path(ConfigFile), &held); err != nil {
		return nil, nil, err
	}
	protected, err := wire.B64.DecodeString(held.DevicePrivateKey)
	if err != nil {
		return nil, nil, err
	}
	seed, err := unprotect(protected)
	if err != nil {
		return nil, nil, err
	}
	return &held, seed, nil
}

// Save writes who this Device is into config.json, and leaves the Policy
// there as it is.
func (s Store) Save(held Config, seed []byte) error {
	if s.Dir == "" {
		return nil
	}
	protected, err := protect(seed)
	if err != nil {
		return err
	}
	held.DevicePrivateKey = wire.B64.EncodeToString(protected)
	// The store is made the daemon's before the key is written into it, not
	// after.
	if err := ClaimDir(s.Dir); err != nil {
		return err
	}
	return configfile.Write(s.Path(ConfigFile), held, true)
}

// Forget removes config.json, the key and the Policy with it, and every
// Appliance's folder, and leaves the folder and its log: what was done on this
// computer stays readable on it after ViewScale is gone, whether it was an
// install or a session.
func (s Store) Forget() error {
	if s.Dir == "" {
		return nil
	}
	if err := os.Remove(s.Path(ConfigFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.RemoveAll(s.Path(configfile.AppliancesFolder))
}

// Installed says a Device is held here.
func (s Store) Installed() bool {
	if s.Dir == "" {
		return false
	}
	_, err := os.Stat(s.Path(ConfigFile))
	return err == nil
}

// FindStore looks for this install's config.json. A copy that does not know
// its install yet holds none.
func FindStore() (Store, *Config, []byte) {
	if Instance == "" {
		return Store{}, nil, nil
	}
	keys := Store{Dir: SystemDir()}
	if held, seed, err := keys.Load(); err == nil {
		return keys, held, seed
	}
	return keys, nil, nil
}
