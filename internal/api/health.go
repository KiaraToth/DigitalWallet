package api

import (
	"net/http"
	"net/http/httputil"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// instrument reports every request to Prometheus, labelled by the route pattern (such as /v1/wallets/{id}/transfers), never the raw path, so ids and tokens never become labels.
func (s *Server) instrument(next http.Handler) http.Handler {
	if s.settings.Metrics == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(wrapped, r)

		route := routePattern(r)
		status := wrapped.Status()
		if status == 0 {
			status = http.StatusOK
		}
		s.settings.Metrics.HTTPRequest(route, r.Method, status, time.Since(started))
	})
}

// health says only whether the program can serve; the container healthcheck uses it.
func (s *Server) health(w http.ResponseWriter, r *http.Request) error {
	if s.settings.Health != nil {
		if err := s.settings.Health.Ready(r.Context()); err != nil {
			return writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "fail"})
		}
	}
	return writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) adminHealth(w http.ResponseWriter, r *http.Request, _ signedIn) error {
	if s.settings.Health == nil {
		return writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "components": []any{}})
	}
	return writeJSON(w, http.StatusOK, s.settings.Health.Report(r.Context()))
}

// grafana passes admin requests on to Grafana, which has no port of its own.
func (s *Server) grafana() http.Handler {
	target := s.settings.GrafanaURL
	if target == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, http.StatusNotFound, "grafana_not_configured", "Grafana is not set up (GRAFANA_URL is empty)")
		})
	}
	return &httputil.ReverseProxy{
		Rewrite: func(proxied *httputil.ProxyRequest) {
			proxied.SetURL(target)
			proxied.Out.Host = proxied.In.Host
			proxied.SetXForwarded()

			out := proxied.Out
			out.Header.Del("Authorization")
			out.Header.Del("X-WEBAUTH-USER")
			cookies := out.Cookies()
			out.Header.Del("Cookie")
			for _, cookie := range cookies {
				if cookie.Name != sessionCookie {
					out.AddCookie(cookie)
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.logger.Warn("grafana did not answer", "error", err)
			writeError(w, http.StatusBadGateway, "grafana_unavailable", "Grafana does not answer")
		},
	}
}

// routePattern is the pattern chi matched, or "unmatched" if none did, which keeps a scanner's random paths from making endless labels.
func routePattern(r *http.Request) string {
	if pattern := chi.RouteContext(r.Context()).RoutePattern(); pattern != "" {
		return pattern
	}
	return "unmatched"
}
