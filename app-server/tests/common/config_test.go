package common_test

import (
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoad(t *testing.T) {
	const admin = "it@acme.example"
	both := func(extra map[string]string) map[string]string {
		m := map[string]string{"ADMIN_EMAIL": admin}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for _, c := range []struct {
		name    string
		args    []string
		env     map[string]string
		wantErr string
		check   func(common.Config) bool
	}{
		{name: "from the environment", env: both(map[string]string{"PORT": "9"}),
			check: func(c common.Config) bool { return c.AdminEmail == admin && c.Port == 9 }},
		{name: "a flag over the environment", args: []string{"-port", "1"}, env: both(map[string]string{"PORT": "9"}),
			check: func(c common.Config) bool { return c.Port == 1 }},
		{name: "the default port", check: func(c common.Config) bool { return c.Port == 8080 }},
		{name: "a port that is no number", env: both(map[string]string{"PORT": ":8080"}), wantErr: "-port"},
		{name: "a port out of range", args: []string{"-port", "65536"}, wantErr: "-port"},
		{name: "port zero", args: []string{"-port", "0"}, wantErr: "-port"},

		{name: "the fixed folders", check: func(c common.Config) bool {
			return c.Data == "/data" && c.Web == "/web" && c.DB == filepath.Join("/data", "app-server.db")
		}},
		{name: "folders for running from source", args: []string{"-data", "here", "-web", "there"}, check: func(c common.Config) bool {
			return c.Data == "here" && c.Web == "there" && c.DB == filepath.Join("here", "app-server.db")
		}},
		{name: "no variable moves the folders", env: both(map[string]string{"DATA": "here", "WEB": "there"}),
			check: func(c common.Config) bool { return c.Data == "/data" && c.Web == "/web" }},

		// Read at first start, so checked there and not here.
		{name: "no admin", check: func(c common.Config) bool { return c.AdminEmail == "" }},
		{name: "a bad admin", args: []string{"-admin-email", "Kevin <k@a.example>"}, check: func(c common.Config) bool { return c.AdminEmail != "" }},
		{name: "the admin password", env: both(map[string]string{"ADMIN_PASSWORD": " a long enough password "}),
			check: func(c common.Config) bool { return c.AdminPassword == "a long enough password" }},
		{name: "the admin password is no flag", args: []string{"-admin-password", "p"}, wantErr: "admin-password"},

		{name: "a certificate with no key", args: []string{"-tls-cert", "c"}, wantErr: "-tls-key"},

		{name: "no STUN by default", check: func(c common.Config) bool { return len(c.STUNURLs) == 0 }},
		{name: "STUN named", env: both(map[string]string{"STUN_URLS": "stun:a.example:3478, stun:b.example:3478"}),
			check: func(c common.Config) bool { return len(c.STUNURLs) == 2 && c.STUNURLs[1] == "stun:b.example:3478" }},

		{name: "mail", env: both(map[string]string{"SMTP_HOST": "mail.example", "SMTP_USER": "u", "SMTP_PASSWORD": "p", "SMTP_FROM": "a@a.example"}),
			check: func(c common.Config) bool {
				return c.SMTPHost == "mail.example" && c.SMTPPort == 587 && c.SMTPUser == "u" && c.SMTPPassword == "p" && c.SMTPFrom == "a@a.example"
			}},
		{name: "mail on its own port", env: both(map[string]string{"SMTP_HOST": "mail.example", "SMTP_PORT": "465", "SMTP_FROM": "a@a.example"}),
			check: func(c common.Config) bool { return c.SMTPPort == 465 }},
		{name: "a bad port", env: both(map[string]string{"SMTP_PORT": "smtp"}), wantErr: "-smtp-port"},
		{name: "mail from nobody", env: both(map[string]string{"SMTP_HOST": "mail.example"}), wantErr: "-smtp-from"},
		{name: "the proxy's header", env: both(map[string]string{"PROXY_IP_HEADER": "CF-Connecting-IP"}),
			check: func(c common.Config) bool { return c.ProxyIPHeader == "CF-Connecting-IP" }},
		{name: "the password is no flag", args: []string{"-admin-email", admin, "-smtp-password", "p"}, wantErr: "smtp-password"},
		{name: "the settings that went", args: []string{"-new-accounts", "open"}, wantErr: "new-accounts"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := common.LoadConfig(c.args, env(c.env))
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err %v, want one naming %s", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !c.check(got) {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

// Reached is the address the request came to, as a browser writes it.
func TestReached(t *testing.T) {
	for _, c := range []struct{ arrived, want string }{
		{"a.example", "https://a.example"},
		{"a.example:8443", "https://a.example:8443"},
		{"A.Example:8443", "https://a.example:8443"},
		{"a.example:443", "https://a.example"},
		{"10.0.4.184:8080", "https://10.0.4.184:8080"},
		{"[2001:db8::1]:8080", "https://[2001:db8::1]:8080"},
		{"[2001:db8::1]:443", "https://[2001:db8::1]"},
	} {
		if got := common.Reached(&http.Request{Host: c.arrived}); got != c.want {
			t.Errorf("arriving as %q: %s, want %s", c.arrived, got, c.want)
		}
	}
}

// The join script writes the address into a shell, so what could not be a
// browser's is no address.
func TestAddressed(t *testing.T) {
	for arrived, want := range map[string]bool{
		"a.example":                true,
		"A.Example:8443":           true,
		"10.0.4.184:8080":          true,
		"[2001:db8::1]:8080":       true,
		"":                         false,
		"a.example:x@evil.example": false,
		"'$(x)":                    false,
		"a.example:8443'$(x)":      false,
		"a.example\n":              false,
		"evil.example/path":        false,
		"$(x).a.example":           false,
		"a b":                      false,
	} {
		if got := common.Addressed(&http.Request{Host: arrived}); got != want {
			t.Errorf("%q: %v", arrived, got)
		}
	}
}
