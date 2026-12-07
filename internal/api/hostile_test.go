package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"digitalwallet/internal/testdb"
)

// Hostile input: SQL, script, giant, malformed and out-of-range values.

var leaks = []string{"SQLSTATE", "pgx", "syntax error", "goroutine", "panic", "runtime error", ".go:", "relation \"", "password_hash"}

func noLeak(t *testing.T, what string, got answer) {
	t.Helper()
	encoded, _ := json.Marshal(got.body)
	for _, word := range leaks {
		if strings.Contains(string(encoded), word) {
			t.Errorf("%s: the answer shows %q: %s", what, word, encoded)
		}
	}
}

func refused(t *testing.T, what string, got answer) {
	t.Helper()
	if got.status < 400 || got.status > 499 {
		t.Errorf("%s: status %d %v, want a 4xx", what, got.status, got.body)
	}
	if errorCode(got) == "" {
		t.Errorf("%s: no error code in %v", what, got.body)
	}
	noLeak(t, what, got)
}

func TestHostileInputIsRefusedAndChangesNothing(t *testing.T) {
	server := start(t)
	ana := server.browser(t)
	anaTag := ana.signUp()
	wallet := ana.openWallet("EUR", "100")
	bob := server.browser(t)
	bob.signUp()
	bobWallet := bob.openWallet("EUR", "")

	injections := []string{
		`' OR '1'='1`,
		`'; DROP TABLE users; --`,
		`" OR ""="`,
		`x'); DELETE FROM entries; --`,
		"1; SELECT pg_sleep(10)",
		`\' UNION SELECT password_hash FROM users --`,
	}

	count := func() (entries int, balances string) {
		err := server.owner.QueryRow(t.Context(),
			`SELECT (SELECT count(*) FROM entries WHERE account_id IN ($1, $2)),
			        (SELECT string_agg(balance::text, ',' ORDER BY id) FROM accounts WHERE id IN ($1, $2))`,
			wallet, bobWallet).Scan(&entries, &balances)
		if err != nil {
			t.Fatal(err)
		}
		return entries, balances
	}
	entriesBefore, balancesBefore := count()

	for _, bad := range injections {
		stranger := server.browser(t)
		got := stranger.call("POST", "/v1/sign-in", map[string]string{"email": bad, "password": bad})
		expect(t, "sign-in with "+bad, got, http.StatusUnauthorized)
		noLeak(t, "sign-in with "+bad, got)
		got = stranger.call("POST", "/v1/sign-in", map[string]string{"email": anaTag + "@example.com' --", "password": "x"})
		expect(t, "sign-in with a comment after the email", got, http.StatusUnauthorized)

		got = stranger.call("POST", "/v1/sign-up", map[string]string{"email": bad, "tag": bad, "name": "x", "password": "correct horse"})
		refused(t, "sign-up with "+bad, got)

		for _, path := range []string{
			"/v1/wallets/" + bad + "/transfers",
			"/v1/wallets/" + bad + "/top-ups",
			"/v1/transfers?limit=" + url.QueryEscape(bad),
		} {
			method := "GET"
			if strings.HasSuffix(path, "top-ups") {
				method = "POST"
			}
			got = ana.call(method, path, map[string]string{"amount": "1"}, "Idempotency-Key", testdb.Unique("k"))
			refused(t, method+" "+path, got)
		}

		got = ana.call("POST", "/v1/transfers", map[string]string{"from_wallet": wallet, "to_user": bad, "amount": "1"}, "Idempotency-Key", testdb.Unique("k"))
		refused(t, "send to user "+bad, got)
		got = ana.call("POST", "/v1/transfers", map[string]string{"from_wallet": wallet, "to_wallet": bobWallet, "amount": bad}, "Idempotency-Key", testdb.Unique("k"))
		refused(t, "send an amount of "+bad, got)
	}

	for _, amount := range []string{"", "0", "-5", "1e9", "NaN", "Infinity", "0.001", "1,5", "99999999999999999999999999", "0x10"} {
		got := ana.call("POST", "/v1/wallets/"+wallet+"/withdrawals", map[string]string{"amount": amount}, "Idempotency-Key", testdb.Unique("k"))
		refused(t, "withdraw "+amount, got)
	}

	got := ana.call("POST", "/v1/wallets/"+wallet+"/withdrawals", map[string]string{"amount": "1"})
	refused(t, "withdraw without an Idempotency-Key", got)

	raw := func(body string, headers ...string) answer {
		request, _ := http.NewRequest("POST", server.url+"/v1/sign-in", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Requested-With", "test")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		result := answer{status: response.StatusCode, body: map[string]any{}}
		json.NewDecoder(response.Body).Decode(&result.body)
		return result
	}
	for name, body := range map[string]string{
		"empty body":       ``,
		"not JSON":         `email=a&password=b`,
		"a JSON array":     `["a","b"]`,
		"a JSON number":    `42`,
		"truncated JSON":   `{"email":"a@b.c","password":`,
		"unknown field":    `{"email":"a@b.c","password":"x","is_admin":true}`,
		"wrong field type": `{"email":123,"password":["x"]}`,
		"deeply nested":    strings.Repeat(`{"a":`, 5000) + `1` + strings.Repeat(`}`, 5000),
		"a huge string":    `{"email":"` + strings.Repeat("a", 200_000) + `","password":"x"}`,
		"NUL bytes":        "{\"email\":\"a\u0000b\",\"password\":\"x\"}",
		"invalid UTF-8":    "{\"email\":\"\xff\xfe\",\"password\":\"x\"}",
		"trailing garbage": `{"email":"a@b.c","password":"x"} {"again":1}`,
	} {
		got := raw(body)
		if got.status < 400 || got.status > 499 {
			t.Errorf("%s: status %d %v, want a 4xx", name, got.status, got.body)
		}
		noLeak(t, name, got)
	}

	request, _ := http.NewRequest("POST", server.url+"/v1/sign-in", io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("a"), 10<<20))))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Requested-With", "test")
	if response, err := http.DefaultClient.Do(request); err == nil {
		response.Body.Close()
		if response.StatusCode < 400 || response.StatusCode > 499 {
			t.Errorf("a 10 MB body: status %d, want a 4xx", response.StatusCode)
		}
	}

	script := `<script>alert(1)</script>`
	tag := testdb.Unique("x")
	xss := server.browser(t)
	expect(t, "sign-up with a script in the name", xss.call("POST", "/v1/sign-up",
		map[string]string{"email": tag + "@example.com", "tag": tag, "name": script, "password": "correct horse"}), http.StatusCreated)
	request, _ = http.NewRequest("GET", server.url+"/v1/me", nil)
	request.Header.Set("X-Requested-With", "test")
	for _, cookie := range xss.client.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if kind := response.Header.Get("Content-Type"); !strings.HasPrefix(kind, "application/json") {
		t.Errorf("the profile is served as %q, want application/json", kind)
	}
	if nosniff := response.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", nosniff)
	}

	profile := string(mustRead(t, response.Body))
	for _, word := range []string{`"password"`, "hash", "secret"} {
		if strings.Contains(strings.ToLower(profile), word) {
			t.Errorf("the profile mentions %q: %s", word, profile)
		}
	}

	expect(t, "top-up of someone else's wallet", bob.call("POST", "/v1/wallets/"+wallet+"/top-ups",
		map[string]string{"amount": "5"}, "Idempotency-Key", testdb.Unique("k")), http.StatusNotFound)
	expect(t, "send from someone else's wallet", bob.call("POST", "/v1/transfers",
		map[string]string{"from_wallet": wallet, "to_wallet": bobWallet, "amount": "5"}, "Idempotency-Key", testdb.Unique("k")), http.StatusNotFound)

	request, _ = http.NewRequest("POST", server.url+"/v1/wallets", strings.NewReader(`{"currency":"EUR"}`))
	request.Header.Set("Content-Type", "application/json")
	for _, cookie := range ana.client.Jar.Cookies(request.URL) {
		request.AddCookie(cookie)
	}
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site POST: status %d, want 403", response.StatusCode)
	}

	entriesAfter, balancesAfter := count()
	if entriesAfter != entriesBefore || balancesAfter != balancesBefore {
		t.Errorf("their ledger changed: %d entries and balances %s, were %d and %s", entriesAfter, balancesAfter, entriesBefore, balancesBefore)
	}
	var injected int
	server.owner.QueryRow(t.Context(), `SELECT count(*) FROM users WHERE tag LIKE '%DROP%' OR email LIKE '%DROP%' OR email LIKE '%'%'`).Scan(&injected)
	if injected != 0 {
		t.Errorf("%d users were made from injected text", injected)
	}
	again := server.browser(t)
	expect(t, "sign-in after the attacks", again.call("POST", "/v1/sign-in",
		map[string]string{"email": anaTag + "@example.com", "password": "correct horse"}), http.StatusOK)
}

func mustRead(t *testing.T, r io.Reader) []byte {
	t.Helper()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
