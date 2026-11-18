package routes_test

import "testing"

// With resolve, a search finds a Device by the name of its Policy, and the
// list sorts by it; without resolve, a search looks at the Device alone.
func TestDevicesSearchAndSortByPolicyName(t *testing.T) {
	w := newWorld(t)
	code := w.want(201, "", w.owner, "POST", w.path("/join-codes"), map[string]any{"kind": "permanent", "segment_id": w.segment(), "policy_id": w.policy()})
	w.joinWith(code["code"], true, "desk")
	found := func(query string) float64 {
		return w.want(200, "", w.owner, "GET", w.path("/devices?"+query), nil)["total"].(float64)
	}
	if n := found("q=Default%20Policy&resolve=true"); n != 1 {
		t.Errorf("a search for the Policy's name with resolve found %v", n)
	}
	if n := found("q=Default%20Policy"); n != 0 {
		t.Errorf("a search for the Policy's name without resolve found %v", n)
	}
	for _, sort := range []string{"policy_name", "group_name", "segment_name"} {
		w.want(200, "", w.owner, "GET", w.path("/devices?sort="+sort), nil)
	}
}
