package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"digitalwallet/web"
)

var built = fstest.MapFS{
	"index.html":         {Data: []byte("<!doctype html><div id=root></div>")},
	"assets/index-1.js":  {Data: []byte("console.log(1)")},
	"assets/index-1.css": {Data: []byte("body{}")},
}

func get(t *testing.T, handler http.Handler, method, target string) (*http.Response, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	response := recorder.Result()
	body, _ := io.ReadAll(response.Body)
	return response, string(body)
}

func TestPage(t *testing.T) {
	page := web.NewPage(built)

	tests := []struct {
		name, method, target string
		status               int
		bodyHas, cache       string
	}{
		{"root is the page", "GET", "/", 200, "<div id=root>", "no-cache"},
		{"index.html is the page", "GET", "/index.html", 200, "<div id=root>", "no-cache"},
		{"page route gets the page", "GET", "/rules", 200, "<div id=root>", "no-cache"},
		{"nested page route gets the page", "GET", "/holds/abc", 200, "<div id=root>", "no-cache"},
		{"assets are cached for good", "GET", "/assets/index-1.js", 200, "console.log", "public, max-age=31536000, immutable"},
		{"missing file is not found", "GET", "/assets/missing.js", 404, "", ""},
		{"missing icon is not found", "GET", "/favicon.ico", 404, "", ""},
		{"escaping the folder stays inside", "GET", "/../../go.mod", 404, "", ""},
		{"escaping to a real file stays inside", "GET", "/../assets/index-1.css", 200, "body{}", "public, max-age=31536000, immutable"},
		{"head works", "HEAD", "/", 200, "", "no-cache"},
		{"post is refused", "POST", "/", 405, "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response, body := get(t, page, test.method, test.target)
			if response.StatusCode != test.status {
				t.Fatalf("status %d, want %d", response.StatusCode, test.status)
			}
			if !strings.Contains(body, test.bodyHas) {
				t.Errorf("body %q does not contain %q", body, test.bodyHas)
			}
			if got := response.Header.Get("Cache-Control"); got != test.cache {
				t.Errorf("Cache-Control %q, want %q", got, test.cache)
			}
		})
	}
}

func TestPageNotBuilt(t *testing.T) {
	page := web.NewPage(fstest.MapFS{".gitkeep": {}})

	response, body := get(t, page, "GET", "/")
	if response.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "npm run build") {
		t.Fatalf("got %d %q, want 503 telling how to build", response.StatusCode, body)
	}
}

func TestMount(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "api") })
	handler := web.Mount(api, web.NewPage(built))

	for target, want := range map[string]string{
		"/v1/nope":                 "api",
		"/v1":                      "api",
		"/v1/currencies":           "api",
		"/grafana/":                "api",
		"/grafana/d/wallet/wallet": "api",
		"/grafanax":                "<div id=root>",
		"/health":                  "<div id=root>", // the Health page; the API's is /v1/health
		"/":                        "<div id=root>",
		"/v1x":                     "<div id=root>",
		"/decisions":               "<div id=root>",
	} {
		if _, body := get(t, handler, "GET", target); !strings.Contains(body, want) {
			t.Errorf("GET %s answered %q, want %q", target, body, want)
		}
	}
}

func TestEmbeddedPageLoads(t *testing.T) {
	response, _ := get(t, web.Page(), "GET", "/")
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d", response.StatusCode)
	}
}
