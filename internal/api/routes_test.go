package api_test

import (
	"net/http"
	"testing"
)

// Who may call what, for every route.
func TestEveryRouteChecksWhoIsCalling(t *testing.T) {
	server := startMonitored(t, true)
	customer, admin := server.browser(t), server.admin(t)
	customer.signUp()
	_, walletKey := admin.makeKey("wallet")
	_, adminKey := admin.makeKey("admin")
	someID := "00000000-0000-0000-0000-000000000001"

	adminRoutes := []struct{ method, path, body string }{
		{"GET", "/v1/rules", ""},
		{"POST", "/v1/rules", `{"rule_id":"x","action":"hold"}`},
		{"POST", "/v1/rules/test", `{}`},
		{"PUT", "/v1/rules/x", `{}`},
		{"GET", "/v1/rules/x/history", ""},
		{"POST", "/v1/rules/x/disable", ""},
		{"GET", "/v1/decisions", ""},
		{"POST", "/v1/decisions/1/replay", ""},
		{"GET", "/v1/holds", ""},
		{"POST", "/v1/holds/" + someID + "/approve", ""},
		{"POST", "/v1/holds/" + someID + "/decline", ""},
		{"PUT", "/v1/currencies/EUR", `{"rate":"1"}`},
		{"GET", "/v1/admin/health", ""},
		{"GET", "/grafana/", ""},
		{"POST", "/grafana/api/ds/query", `{}`},
	}
	for _, route := range adminRoutes {
		name := route.method + " " + route.path
		bearer := func(key string) []string { return []string{"Authorization", "Bearer " + key} }

		if got := plain(t, server.testServer, route.method, route.path, route.body, "X-Requested-With", "test"); got.status != http.StatusUnauthorized {
			t.Errorf("%s signed out: %d, want 401", name, got.status)
		}
		if got := customer.call(route.method, route.path, jsonOrNil(route.body)); got.status != http.StatusForbidden || errorCode(got) != "not_admin" {
			t.Errorf("%s as a customer: %d %v, want 403 not_admin", name, got.status, got.body)
		}
		if got := plain(t, server.testServer, route.method, route.path, route.body, bearer(walletKey)...); got.status != http.StatusForbidden || errorCode(got) != "not_admin" {
			t.Errorf("%s with an admin's wallet-scope key: %d %v, want 403 not_admin", name, got.status, got.body)
		}
		if got := plain(t, server.testServer, route.method, route.path, route.body, bearer(adminKey)...); got.status == http.StatusUnauthorized || got.status == http.StatusForbidden {
			t.Errorf("%s with an admin-scope key: %d, want it let through", name, got.status)
		}
	}

	for _, path := range []string{"/v1/wallets", "/v1/overview", "/v1/transfers", "/v1/me"} {
		_, key := customer.makeKey("wallet")
		got := plain(t, server.testServer, "GET", path, "", "Authorization", "Bearer "+key)
		if got.status != http.StatusOK {
			t.Errorf("GET %s with a wallet key: %d %v, want 200", path, got.status, got.body)
		}
	}

	_, key := customer.makeKey("wallet")
	for _, route := range []struct{ method, path string }{
		{"GET", "/v1/me/api-keys"}, {"POST", "/v1/me/api-keys"}, {"GET", "/v1/me/sessions"}, {"POST", "/v1/sign-out"},
	} {
		got := plain(t, server.testServer, route.method, route.path, `{"name":"n","scope":"wallet"}`, "Authorization", "Bearer "+key)
		if got.status != http.StatusForbidden || errorCode(got) != "session_required" {
			t.Errorf("%s %s with a key: %d %v, want 403 session_required", route.method, route.path, got.status, got.body)
		}
	}
}

func jsonOrNil(raw string) any {
	if raw == "" {
		return nil
	}
	return rawJSON(raw)
}

// rawJSON is sent as it is by browser.call, which marshals its body.
type rawJSON string

func (r rawJSON) MarshalJSON() ([]byte, error) { return []byte(r), nil }
