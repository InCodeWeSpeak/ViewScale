package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// scratch is an app server this run builds from the repository and starts on
// its own: a fresh database in a folder of its own, an owner with a password
// only this run knows, and the folder removed at the end. Checks that need the
// database run only here, through the app server's own sql command, so the
// fast tier against a live server needs nothing but HTTP.
type scratch struct {
	dir, bin, db string
	cmd          *exec.Cmd
	email        string
	password     string
	log          bytes.Buffer
}

// repoRoot is the folder holding app-server/ and vsmachine/, found from where
// the run was started.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "app-server", "go.mod")); err == nil {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", errors.New("no app-server/go.mod above the folder the run started in")
		}
		dir = up
	}
}

// startScratch builds the app server and starts it on a free port.
func startScratch() (*scratch, error) {
	root, err := repoRoot()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "smoke-scratch-")
	if err != nil {
		return nil, err
	}
	s := &scratch{dir: dir, bin: filepath.Join(dir, "app-server"), db: filepath.Join(dir, "data", "app-server.db"),
		email: "owner@smoke.test", password: secret()}
	build := exec.Command("go", "-C", filepath.Join(root, "app-server"), "build", "-o", s.bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		s.stop()
		return nil, fmt.Errorf("building the app server: %v: %s", err, out)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.stop()
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	s.cmd = exec.Command(s.bin, "-data", filepath.Join(dir, "data"), "-web", filepath.Join(root, "web"),
		"-downloads", filepath.Join(root, "vsmachine", "downloads"), "-port", fmt.Sprint(port))
	// The owner's password is a secret, so it goes in the environment, never
	// on the command line.
	s.cmd.Env = append(os.Environ(), "OWNER_EMAIL="+s.email, "OWNER_PASSWORD="+s.password)
	s.cmd.Stdout, s.cmd.Stderr = &s.log, &s.log
	if err := s.cmd.Start(); err != nil {
		s.stop()
		return nil, err
	}
	server = fmt.Sprintf("https://127.0.0.1:%d", port)
	for deadline := time.Now().Add(30 * time.Second); ; {
		if res, err := web.Get(server + "/api/sign-in"); err == nil {
			res.Body.Close()
			return s, nil
		}
		if time.Now().After(deadline) {
			s.stop()
			return nil, fmt.Errorf("the scratch app server did not answer in 30s: %s", tail(s.log.String(), 500))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// stop ends the app server and removes its folder.
func (s *scratch) stop() {
	if s.cmd != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
		s.cmd.Wait()
	}
	os.RemoveAll(s.dir)
}

// sql runs statements, separated by ";\n", through the app server's own sql
// command, and answers the rows of the last one.
func (s *scratch) sql(statements string) ([]map[string]any, error) {
	var stderr bytes.Buffer
	cmd := exec.Command(s.bin, "sql", "-db", s.db, "-command", statements)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("sql: %v: %s", err, tail(stderr.String()+string(out), 300))
	}
	var rows [][]map[string]any
	if err := json.Unmarshal(out, &rows); err != nil || len(rows) == 0 {
		return nil, fmt.Errorf("sql said: %s", tail(string(out), 200))
	}
	return rows[len(rows)-1], nil
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
