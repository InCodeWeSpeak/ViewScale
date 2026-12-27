// Policy: a Policy as a Device holds it: its levels, the
// canonical text they are hashed as, and the hash kept on the Policy.
//
// The hash is worked out here alone. A Device reports the hash it was
// handed and never builds one.

package common

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"
)

// PolicyLevels are what each setting can be.
var PolicyLevels = []string{"disabled", "prompt", "allow"}

// Handed is every level a Device is handed, in the order it is hashed.
var Handed = []string{
	"person_connect",
	"agent_connect",
	"person_commands",
	"agent_commands",
	"person_screen_view",
	"agent_screen_view",
	"person_screen_control",
	"agent_screen_control",
	"person_files",
	"agent_files",
	"person_elevate",
	"agent_elevate",
	"jump_server",
}

// ForDevice is the Policy as a Device is handed it: its id, its name, and
// each level in Handed, a level with no known name being disabled.
type ForDevice struct {
	ID     string
	Name   string
	Levels map[string]string
}

// PolicyOf is the Policy in row as a Device is handed it.
func PolicyOf(row *Row) ForDevice {
	p := ForDevice{Levels: map[string]string{}}
	p.ID, _ = row.String("id")
	p.Name, _ = row.String("name")
	for _, col := range Handed {
		v, _ := row.String(col)
		if !slices.Contains(PolicyLevels, v) {
			v = "disabled"
		}
		p.Levels[col] = v
	}
	return p
}

// Canonical is the text a Policy's rules are hashed as.
func Canonical(p ForDevice) string {
	var b strings.Builder
	b.WriteString("viewscale-policy-5\nid=" + p.ID + "\n")
	for _, col := range Handed {
		b.WriteString(col + "=" + p.Levels[col] + "\n")
	}
	return b.String()
}

// PolicyHash is what a Device holding p holds: its rules.
func PolicyHash(p ForDevice) string {
	return sum(Canonical(p))
}

// PolicyCols are a Policy's columns, as its route answers them.
const PolicyCols = "id,name,description,hash,person_connect,agent_connect,person_commands,agent_commands,person_screen_view,agent_screen_view,person_screen_control,agent_screen_control,person_files,agent_files,person_elevate,agent_elevate,jump_server,updated_at"

// Rehash works the Policy's hash out again and keeps it, whenever its rules
// change. Its name and description are not in it, so renaming changes nothing a Device
// does. Empty when there is no such Policy.
func Rehash(ctx context.Context, q Querier, policyID string) (string, error) {
	row, err := One(ctx, q, "SELECT "+PolicyCols+" FROM policies WHERE id=?", policyID)
	if err != nil || row == nil {
		return "", err
	}
	hash := PolicyHash(PolicyOf(row))
	_, err = q.ExecContext(ctx, "UPDATE policies SET hash=? WHERE id=?", hash, policyID)
	return hash, err
}

// sum is SHA-256, base64url without padding, as the app server writes a hash.
func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
