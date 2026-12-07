package api

import (
	"net/http"
	"time"

	"digitalwallet/internal/apikeys"
)

type apiKeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scope      string     `json:"scope"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`

	// Key is the secret.
	Key string `json:"key,omitempty"`
}

func viewAPIKey(key apikeys.Key, secret string) apiKeyView {
	view := apiKeyView{ID: key.ID, Name: key.Name, Prefix: key.Prefix, Scope: key.Scope,
		CreatedAt: key.CreatedAt.UTC(), Key: secret}
	if key.LastUsedAt != nil {
		used := key.LastUsedAt.UTC()
		view.LastUsedAt = &used
	}
	return view
}

func (s *Server) apiKeys(w http.ResponseWriter, r *http.Request, me signedIn) error {
	keys, err := s.keys.List(r.Context(), me.user.ID)
	if err != nil {
		return err
	}
	views := make([]apiKeyView, len(keys))
	for i, key := range keys {
		views[i] = viewAPIKey(key, "")
	}
	return writeJSON(w, http.StatusOK, map[string]any{"api_keys": views})
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var body struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	key, secret, err := s.keys.Create(r.Context(), me.user.ID, me.user.IsAdmin, body.Name, body.Scope)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	return writeJSON(w, http.StatusCreated, viewAPIKey(key, secret))
}

func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request, me signedIn) error {
	if err := s.keys.Revoke(r.Context(), me.user.ID, r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
