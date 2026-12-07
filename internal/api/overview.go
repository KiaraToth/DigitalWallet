package api

import "net/http"

func (s *Server) overview(w http.ResponseWriter, r *http.Request, me signedIn) error {
	latest, err := s.rules.Latest(r.Context())
	if err != nil {
		return err
	}
	var version int64
	activeRules := 0
	for _, rule := range latest {
		version = max(version, rule.Version)
		if rule.Enabled {
			activeRules++
		}
	}

	stats, err := s.rules.Stats(r.Context(), me.user.ID)
	if err != nil {
		return err
	}
	problems, err := s.ledger.CheckDrift(r.Context())
	if err != nil {
		return err
	}

	return writeJSON(w, http.StatusOK, map[string]any{
		"fraud": map[string]any{
			"rule_set_version": version,
			"active_rules":     activeRules,
			"time_limit_ms":    s.settings.FraudTimeLimit.Milliseconds(),
			"fallback":         s.settings.FraudFallback,
			"checked":          stats.Checked,
			"declined":         stats.Declined,
			"held":             stats.Held,
			"average_ms":       stats.AverageMS,
		},
		"ledger": map[string]any{
			"balanced": len(problems) == 0,
			"problems": len(problems),
		},
	})
}
