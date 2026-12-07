package health_test

import (
	"net/http/httptest"
	"strings"

	"digitalwallet/internal/metrics"
)

func scrape(m *metrics.Metrics) string {
	recorder := httptest.NewRecorder()
	m.Handler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	return recorder.Body.String()
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
