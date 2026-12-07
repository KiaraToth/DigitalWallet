package api

import (
	"net/http"
	"strconv"
	"time"

	"digitalwallet/internal/fraud"
)

const draftTestDecisions = 1000

type decisionView struct {
	ID             int64        `json:"id"`
	TransferID     string       `json:"transfer_id"`
	AccountID      string       `json:"account_id"`
	Answer         string       `json:"answer"`
	RuleID         *string      `json:"rule_id,omitempty"`
	RuleSetVersion int64        `json:"rule_set_version"`
	Inputs         fraud.Inputs `json:"inputs,omitempty"`
	Fallback       bool         `json:"fallback"`
	DurationMS     float64      `json:"duration_ms"`
	CreatedAt      time.Time    `json:"created_at"`
}

type ruleVersionView struct {
	fraud.Rule
	Version   int64     `json:"version"`
	Enabled   bool      `json:"enabled"`
	ChangedBy *string   `json:"changed_by,omitempty"`
	ChangedAt time.Time `json:"changed_at"`
}

func viewRuleVersions(versions []fraud.RuleVersion) []ruleVersionView {
	views := make([]ruleVersionView, len(versions))
	for i, v := range versions {
		views[i] = ruleVersionView{Rule: v.Rule, Version: v.Version, Enabled: v.Enabled, ChangedBy: v.ChangedBy, ChangedAt: v.ChangedAt.UTC()}
	}
	return views
}

func (s *Server) listRules(w http.ResponseWriter, r *http.Request, me signedIn) error {
	latest, err := s.rules.Latest(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"rules": viewRuleVersions(latest)})
}

func (s *Server) ruleHistory(w http.ResponseWriter, r *http.Request, me signedIn) error {
	history, err := s.rules.History(r.Context(), r.PathValue("rule_id"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"versions": viewRuleVersions(history)})
}

func (s *Server) saveRule(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var rule fraud.Rule
	if err := readJSON(w, r, &rule); err != nil {
		return err
	}
	if pathID := r.PathValue("rule_id"); pathID != "" {
		rule.RuleID = pathID
	}
	version, err := s.rules.Save(r.Context(), rule, me.user.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"version": version})
}

func (s *Server) disableRule(w http.ResponseWriter, r *http.Request, me signedIn) error {
	version, err := s.rules.Disable(r.Context(), r.PathValue("rule_id"), me.user.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{"version": version})
}

func (s *Server) testRule(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var draft fraud.Rule
	if err := readJSON(w, r, &draft); err != nil {
		return err
	}
	result, err := s.rules.TestDraft(r.Context(), draft, draftTestDecisions)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]int{"checked": result.Checked, "changed": result.Changed, "skipped": result.Skipped})
}

func (s *Server) decisions(w http.ResponseWriter, r *http.Request, me signedIn) error {
	count, err := limit(r)
	if err != nil {
		return err
	}
	query := r.URL.Query()
	decisions, err := s.rules.Decisions(r.Context(), fraud.DecisionFilter{
		AccountID: query.Get("account"), TransferID: query.Get("transfer"), RuleID: query.Get("rule"),
	}, count)
	if err != nil {
		return err
	}
	views := make([]decisionView, len(decisions))
	for i, d := range decisions {
		views[i] = decisionView{ID: d.ID, TransferID: d.TransferID, AccountID: d.AccountID, Answer: d.Answer,
			RuleID: d.RuleID, RuleSetVersion: d.RuleSetVersion, Inputs: d.Inputs, Fallback: d.Fallback,
			DurationMS: d.DurationMS, CreatedAt: d.CreatedAt.UTC()}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"decisions": views})
}

func (s *Server) replay(w http.ResponseWriter, r *http.Request, me signedIn) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return fraud.ErrDecisionNotFound
	}
	replay, err := s.rules.Replay(r.Context(), id)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, map[string]any{
		"decision_id":      replay.DecisionID,
		"rule_set_version": replay.RuleSetVersion,
		"saved":            map[string]string{"answer": replay.SavedAnswer, "rule_id": replay.SavedRuleID},
		"replayed":         map[string]string{"answer": replay.ReplayedAnswer, "rule_id": replay.ReplayedRuleID},
		"matches":          replay.Matches,
	})
}

func (s *Server) holds(w http.ResponseWriter, r *http.Request, me signedIn) error {
	count, err := limit(r)
	if err != nil {
		return err
	}
	items, err := s.ledger.Holds(r.Context(), count)
	if err != nil {
		return err
	}
	loaded, err := s.loadCurrencies(r.Context())
	if err != nil {
		return err
	}
	holds := loaded.transfers(items)
	for i := range holds {
		expires := holds[i].CreatedAt.Add(s.settings.HoldExpiry)
		holds[i].ExpiresAt = &expires
	}
	return writeJSON(w, http.StatusOK, map[string]any{"holds": holds})
}

func (s *Server) approveHold(w http.ResponseWriter, r *http.Request, me signedIn) error {
	transfer, err := s.ledger.ApproveHold(r.Context(), me.user.ID, r.PathValue("id"))
	if err != nil {
		return err
	}
	return s.writeTransfer(w, r, transfer)
}

func (s *Server) declineHold(w http.ResponseWriter, r *http.Request, me signedIn) error {
	transfer, err := s.ledger.DeclineHold(r.Context(), me.user.ID, r.PathValue("id"))
	if err != nil {
		return err
	}
	return s.writeTransfer(w, r, transfer)
}

func (s *Server) setRate(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var body struct {
		Rate string `json:"rate"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	if err := s.ledger.SetRate(r.Context(), r.PathValue("code"), body.Rate); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
