// Passwords: the default way in. Kept as argon2id hashes, never as they were
// typed.

package common

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonLength  = 32
	// PasswordLongest bounds what is accepted.
	PasswordLongest = 200
)

// HashPassword is a password as it is stored.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonLength)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(sum)), nil
}

// noPassword is a hash nobody's password matches, compared against when an
// account has none, so a wrong address takes as long as a wrong password.
var noPassword = sync.OnceValue(func() string {
	h, err := HashPassword("no account has this password")
	if err != nil {
		panic(err)
	}
	return h
})

// PasswordMatches is whether password is the one stored. An empty stored hash
// never matches, and takes as long as one that does not.
func PasswordMatches(stored, password string) bool {
	known := stored != ""
	if !known {
		stored = noPassword()
	}
	parts := strings.Split(stored, "$")
	if len(parts) != 6 {
		return false
	}
	var memory, passes uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, passes, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1 && known
}

// RunSetPassword is `app-server set-password -db FILE -email ADDRESS`, the
// password read from standard input so it stays out of the process list: how
// somebody who lost theirs gets back in on an app server with no mail.
func RunSetPassword(args []string) error {
	fs := flag.NewFlagSet("set-password", flag.ContinueOnError)
	path := fs.String("db", DefaultDB, "the SQLite file")
	email := fs.String("email", "", "the account's email")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if _, err := os.Stat(*path); err != nil {
		return err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return errors.New("give the password on standard input")
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return errors.New("give the password on standard input")
	}
	if len(password) > PasswordLongest {
		return fmt.Errorf("a password is at most %d characters", PasswordLongest)
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	ctx := context.Background()
	db, err := OpenStore(ctx, *path)
	if err != nil {
		return err
	}
	defer db.Close()
	res, err := db.ExecContext(ctx, "UPDATE users SET password_hash=? WHERE email=?", hash, strings.ToLower(strings.TrimSpace(*email)))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no such account")
	}
	return nil
}
