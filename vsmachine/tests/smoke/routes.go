package main

import (
	"net/url"
	"regexp"
	"strings"
)

// route is one thing the app server answers, as the door and hostile-input
// sweeps ask it. A route added to the app server is added here.
type route struct {
	method string
	// The path with its {{variables}}, and the query keys it names.
	path  string
	query []string
	body  string
}

var variable = regexp.MustCompile(`\{\{(\w+)\}\}`)

// fill puts values in for a route's variables: what ids gives, or a made-up id
// of the right kind.
func fill(path string, ids map[string]string) string {
	return variable.ReplaceAllStringFunc(path, func(m string) string {
		name := m[2 : len(m)-2]
		if v, ok := ids[name]; ok {
			return url.PathEscape(v)
		}
		return madeUp(name)
	})
}

var routeList = []route{
	{method: "GET", path: "/api/sign-in"},
	{method: "POST", path: "/api/sessions", body: "{\n  \"email\": \"{{email}}\",\n  \"password\": \"not the password\"\n}"},
	{method: "POST", path: "/api/sessions", body: "{\n  \"step\": \"none\",\n  \"code\": \"123-456\"\n}"},
	{method: "GET", path: "/api/sign-in/sso"},
	{method: "GET", path: "/api/sign-in/sso/callback", query: []string{"code", "state"}},
	{method: "POST", path: "/api/sign-in/iap"},
	{method: "GET", path: "/api/settings", query: []string{"key", "resolve"}},
	// Each body is one the route refuses, so a sweep changes no setting.
	{method: "PATCH", path: "/api/settings/sign_in", body: "{\n  \"value\": {\n    \"password\": {\n      \"enabled\": true\n    }\n  }\n}"},
	{method: "PATCH", path: "/api/settings/two_factor", body: "{\n  \"value\": {\n    \"method\": \"both\"\n  }\n}"},
	{method: "PATCH", path: "/api/settings/mail", body: "{\n  \"value\": {\n    \"port\": 0\n  }\n}"},
	{method: "POST", path: "/api/settings/mail/test"},
	{method: "PATCH", path: "/api/settings/personal_devices", body: "{\n  \"value\": {\n    \"limit\": 5\n  }\n}"},
	{method: "PATCH", path: "/api/settings/archive_inactive_days", body: "{\n  \"value\": -1\n}"},
	{method: "PATCH", path: "/api/settings/retention_days", body: "{\n  \"value\": -1\n}"},
	{method: "GET", path: "/api/members", query: []string{"role", "disabled_at", "active_from", "active_until", "segment_id", "policy_id", "device_id", "q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "GET", path: "/api/members?invitable_to={{deviceId}}", query: []string{"q", "page", "limit"}},
	{method: "POST", path: "/api/members", body: "{\n  \"email\": \"{{email}}\",\n  \"role\": \"operator\",\n  \"password\": \"a long enough password\"\n}"},
	{method: "PATCH", path: "/api/members/{{userId}}", body: "{\n  \"role\": \"power\"\n}"},
	{method: "DELETE", path: "/api/members/{{userId}}"},
	{method: "GET", path: "/api/members?user_id=me", query: []string{"resolve"}},
	{method: "GET", path: "/api/me"},
	{method: "PATCH", path: "/api/members/me", body: "{\n  \"first_name\": \"Kevin\",\n  \"last_name\": \"Duarte\"\n}"},
	{method: "POST", path: "/api/members/me/totp", body: "{}"},
	{method: "POST", path: "/api/members/me/totp/verify", body: "{\n  \"code\": \"123-456\"\n}"},
	{method: "DELETE", path: "/api/members/me/totp"},
	{method: "DELETE", path: "/api/members/{{userId}}/totp"},
	{method: "DELETE", path: "/api/members/me/sessions"},
	{method: "DELETE", path: "/api/members/{{userId}}/sessions"},
	{method: "GET", path: "/api/segments", query: []string{"q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "POST", path: "/api/segments", body: "{\n  \"name\": \"Warehouse\",\n  \"description\": \"\"\n}"},
	{method: "PATCH", path: "/api/segments/{{segmentId}}", body: "{\n  \"name\": \"Warehouse\",\n  \"description\": \"\"\n}"},
	{method: "DELETE", path: "/api/segments/{{segmentId}}"},
	{method: "POST", path: "/api/members/{{userId}}/segments/{{segmentId}}"},
	{method: "DELETE", path: "/api/members/{{userId}}/segments/{{segmentId}}"},
	{method: "POST", path: "/api/members/{{userId}}/policies/{{policyId}}"},
	{method: "DELETE", path: "/api/members/{{userId}}/policies/{{policyId}}"},
	{method: "POST", path: "/api/members/{{userId}}/devices/{{deviceId}}"},
	{method: "DELETE", path: "/api/members/{{userId}}/devices/{{deviceId}}"},
	{method: "GET", path: "/api/groups", query: []string{"q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "POST", path: "/api/groups", body: "{\n  \"name\": \"Reception\",\n  \"description\": \"\"\n}"},
	{method: "PATCH", path: "/api/groups/{{groupId}}", body: "{\n  \"name\": \"Reception\"\n}"},
	{method: "DELETE", path: "/api/groups/{{groupId}}"},
	{method: "POST", path: "/api/devices", body: "{\n  \"name\": \"\",\n  \"jump_server_id\": \"\",\n  \"address\": \"\",\n  \"protocol\": \"ssh\",\n  \"port\": 22\n}"},
	{method: "GET", path: "/api/devices", query: []string{"id", "archived_at", "archived_at_from", "owner_id", "segment_id", "group_id", "policy_id", "session", "shared_by", "shared_by_from", "q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "PATCH", path: "/api/devices/{{deviceId}}", body: "{\n  \"name\": \"{{deviceName}}\",\n  \"policy_id\": \"{{policyId}}\",\n  \"segment_id\": \"{{segmentId}}\",\n  \"group_id\": null,\n  \"owner_id\": null,\n  \"person_notes\": \"\",\n  \"agent_notes\": \"\"\n}"},
	{method: "POST", path: "/api/devices/{{deviceId}}/install", body: "{\n  \"segment_id\": \"{{segmentId}}\",\n  \"policy_id\": null\n}"},
	{method: "DELETE", path: "/api/devices/{{deviceId}}", body: "{\n  \"confirm\": \"{{deviceName}}\"\n}"},
	{method: "GET", path: "/api/join-codes", query: []string{"kind", "q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "POST", path: "/api/join-codes", body: "{\n  \"kind\": \"temporary\",\n  \"label\": \"\",\n  \"segment_id\": \"{{segmentId}}\",\n  \"policy_id\": \"{{policyId}}\"\n}"},
	{method: "DELETE", path: "/api/join-codes/{{code}}"},
	{method: "GET", path: "/api/devices/{{deviceId}}/connect", query: []string{"viewerKey"}},
	{method: "GET", path: "/api/devices/{{deviceId}}/invites", query: []string{"ended_at", "ended_at_from", "user_id", "invited_by_id", "q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "POST", path: "/api/devices/{{deviceId}}/invites", body: "{\n  \"user_id\": \"{{userId}}\"\n}"},
	{method: "DELETE", path: "/api/devices/{{deviceId}}/invites/{{inviteId}}"},
	{method: "GET", path: "/api/instructions", query: []string{"device_id"}},
	{method: "PATCH", path: "/api/instructions/{{policyId}}", body: "{\n  \"person_instruction\": \"\",\n  \"agent_instruction\": \"\"\n}"},
	{method: "GET", path: "/api/policies", query: []string{"q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "POST", path: "/api/policies", body: "{\n  \"name\": \"Locked down\",\n  \"description\": \"\",\n  \"person_connect\": \"allow\",\n  \"agent_connect\": \"prompt\",\n  \"person_commands\": \"prompt\",\n  \"agent_commands\": \"off\",\n  \"person_screen_view\": \"allow\",\n  \"agent_screen_view\": \"off\",\n  \"person_screen_control\": \"prompt\",\n  \"agent_screen_control\": \"off\",\n  \"person_files\": \"off\",\n  \"person_elevate\": \"prompt\",\n  \"agent_elevate\": \"off\"\n}"},
	{method: "PATCH", path: "/api/policies/{{policyId}}", body: "{\n  \"person_commands\": \"allow\"\n}"},
	{method: "DELETE", path: "/api/policies/{{policyId}}"},
	{method: "GET", path: "/api/sessions", query: []string{"user_id", "kind", "revoked_at", "expires_at_from", "q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "GET", path: "/api/sessions?user_id=me", query: []string{"kind", "revoked_at", "expires_at_from", "q", "sort", "dir", "page", "limit", "resolve"}},
	{method: "DELETE", path: "/api/sessions/current"},
	{method: "DELETE", path: "/api/sessions/{{sessionId}}"},
	{method: "GET", path: "/api/audit", query: []string{"q", "device_id", "actor_email", "actor_name", "actor_type", "method", "status", "ts_from", "ts_to", "sort", "dir", "page", "limit", "resolve"}},
	{method: "GET", path: "/.well-known/oauth-protected-resource/api/mcp"},
	{method: "GET", path: "/.well-known/oauth-authorization-server/api/mcp"},
	{method: "GET", path: "/.well-known/openid-configuration/api/mcp"},
	{method: "POST", path: "/api/mcp/oauth/register", body: "{\n  \"client_name\": \"My client\",\n  \"redirect_uris\": [\n    \"http://127.0.0.1:8976/callback\"\n  ]\n}"},
	{method: "GET", path: "/api/mcp/oauth/authorize", query: []string{"client_id", "redirect_uri", "response_type", "scope", "state", "code_challenge", "code_challenge_method", "resource"}},
	{method: "POST", path: "/api/mcp/oauth/authorize", body: "{}"},
	{method: "POST", path: "/api/mcp/oauth/token", body: "{\n  \"grant_type\": \"authorization_code\",\n  \"code\": \"\",\n  \"client_id\": \"\",\n  \"code_verifier\": \"\"\n}"},
	{method: "GET", path: "/api/mcp/oauth/jwks"},
	{method: "POST", path: "/api/mcp/oauth/revoke", body: "{\n  \"token\": \"\"\n}"},
	{method: "POST", path: "/api/mcp", body: "{\n  \"jsonrpc\": \"2.0\",\n  \"id\": 1,\n  \"method\": \"tools/list\"\n}"},
	{method: "DELETE", path: "/api/mcp"},
	{method: "POST", path: "/api/daemon", body: "{\n  \"code\": \"123-456\",\n  \"publicKey\": \"\",\n  \"hostname\": \"lab-vm-02\",\n  \"os\": \"windows\",\n  \"osVersion\": \"10.0.26200\",\n  \"arch\": \"amd64\",\n  \"vsmachineVersion\": \"0.52.0\",\n  \"installed\": true,\n  \"runAs\": \"system\"\n}"},
	{method: "GET", path: "/api/daemon/{{deviceId}}/connect"},
	{method: "GET", path: "/api/daemon/downloads/join.ps1", query: []string{"code"}},
	{method: "GET", path: "/api/daemon/downloads/join.sh", query: []string{"code"}},
	{method: "GET", path: "/api/daemon/join-codes", query: []string{"code"}},
	{method: "GET", path: "/api/guests/{{inviteId}}"},
	{method: "POST", path: "/api/guests/{{inviteId}}/join", body: "{\n  \"token\": \"\"\n}"},
	{method: "GET", path: "/api/guests/{{inviteId}}/connect", query: []string{"viewerKey"}},
}

// madeUp is an id nothing has, shaped like the kind the variable names.
func madeUp(name string) string {
	prefix := map[string]string{
		"deviceId": "mch_", "userId": "usr_", "segmentId": "seg_", "groupId": "grp_", "policyId": "pol_",
		"sessionId": "ses_", "keyId": "ses_", "inviteId": "inv_", "id": "idn_",
	}[name]
	switch name {
	case "code":
		return "000-000"
	case "provider":
		return "sso"
	}
	return prefix + "smokenone00"
}

// needsCredential is whether a route answers only somebody signed in: every
// route under /api but the Device's own (the join check among them) and the ones a sign-in
// starts from. The agent endpoint is under /api too.
func (r route) needsCredential() bool {
	p := r.path
	switch {
	case p == "/api/daemon" || strings.HasPrefix(p, "/api/daemon/"):
		return false
	// Signing in is how a credential is had.
	case strings.HasPrefix(p, "/api/sign-in"), r.method == "POST" && p == "/api/sessions":
		return false
	// OAuth is how an agent gets a token: its endpoints answer anybody.
	case strings.HasPrefix(p, "/api/mcp/oauth/"):
		return false
	// A guest link is joined here for a Connection: the link's secret is the
	// credential, sent in the body, and there is no session yet to refuse.
	case r.method == "POST" && strings.HasSuffix(p, "/join"):
		return false
	case strings.HasPrefix(p, "/api/"):
		return true
	}
	return false
}

// upgrade is whether a route is the Device's channel, a WebSocket.
func (r route) upgrade() bool { return strings.HasSuffix(r.path, "/connect") }
