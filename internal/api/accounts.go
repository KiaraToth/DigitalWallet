package api

import (
	"net/http"
	"strings"
	"time"

	"digitalwallet/internal/apikeys"
	"digitalwallet/internal/users"
)

const sessionCookie = "session"

type userView struct {
	ID                string    `json:"id"`
	Email             string    `json:"email"`
	Tag               string    `json:"tag"`
	Name              string    `json:"name"`
	TimeZone          string    `json:"time_zone"`
	IsAdmin           bool      `json:"is_admin"`
	PasswordChangedAt time.Time `json:"password_changed_at"`
	CreatedAt         time.Time `json:"created_at"`
}

type sessionView struct {
	ID         string    `json:"id"`
	UserAgent  string    `json:"user_agent"`
	Remember   bool      `json:"remember"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

func viewUser(user users.User) userView {
	return userView{ID: user.ID, Email: user.Email, Tag: user.Tag, Name: user.Name, TimeZone: user.TimeZone,
		IsAdmin: user.IsAdmin, PasswordChangedAt: user.PasswordChangedAt.UTC(), CreatedAt: user.CreatedAt.UTC()}
}

// bearer reports whether the request carries an API key.
func bearer(r *http.Request) bool {
	return r.Header.Get("Authorization") != ""
}

func (s *Server) signedIn(r *http.Request) (signedIn, error) {
	if bearer(r) {
		return s.signedInByKey(r)
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return signedIn{}, users.ErrNotSignedIn
	}
	user, sessionID, err := s.users.Authenticate(r.Context(), cookie.Value)
	return signedIn{user: user, sessionID: sessionID}, err
}

// signedInByKey is the API-key way in.
func (s *Server) signedInByKey(r *http.Request) (signedIn, error) {
	scheme, secret, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return signedIn{}, apikeys.ErrInvalidKey
	}
	caller, err := s.keys.Authenticate(r.Context(), strings.TrimSpace(secret))
	if err != nil {
		return signedIn{}, err
	}
	user, err := s.users.User(r.Context(), caller.UserID)
	if err != nil {
		return signedIn{}, err
	}
	return signedIn{user: user, keyID: caller.KeyID, keyScope: caller.Scope}, nil
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, email, password string, remember bool) (users.User, error) {
	userAgent := r.UserAgent()
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	token, err := s.users.SignIn(r.Context(), email, password, userAgent, remember)
	if err != nil {
		return users.User{}, err
	}
	user, _, err := s.users.Authenticate(r.Context(), token)
	if err != nil {
		return users.User{}, err
	}

	cookie := &http.Cookie{Name: sessionCookie, Value: token, Path: "/",
		HttpOnly: true, Secure: s.settings.SecureCookie, SameSite: http.SameSiteLaxMode}
	if remember {
		cookie.MaxAge = int(users.RememberFor.Seconds())
	}
	http.SetCookie(w, cookie)
	return user, nil
}

func (s *Server) signUp(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Email    string `json:"email"`
		Tag      string `json:"tag"`
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	form := users.SignUpForm{Email: body.Email, Tag: body.Tag, Name: body.Name, Password: body.Password}
	if _, err := s.users.SignUp(r.Context(), form); err != nil {
		return err
	}
	user, err := s.startSession(w, r, body.Email, body.Password, false)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, viewUser(user))
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	user, err := s.startSession(w, r, body.Email, body.Password, body.Remember)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, viewUser(user))
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request, me signedIn) error {
	if err := s.users.SignOut(r.Context(), me.sessionID); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.settings.SecureCookie, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, me signedIn) error {
	return writeJSON(w, http.StatusOK, viewUser(me.user))
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var body struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		TimeZone string `json:"time_zone"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	user, err := s.users.UpdateProfile(r.Context(), me.user.ID, users.Profile{Email: body.Email, Name: body.Name, TimeZone: body.TimeZone})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, viewUser(user))
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, me signedIn) error {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := readJSON(w, r, &body); err != nil {
		return err
	}
	if err := s.users.ChangePassword(r.Context(), me.user.ID, me.sessionID, body.CurrentPassword, body.NewPassword); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request, me signedIn) error {
	sessions, err := s.users.Sessions(r.Context(), me.user.ID)
	if err != nil {
		return err
	}
	views := make([]sessionView, len(sessions))
	for i, session := range sessions {
		views[i] = sessionView{ID: session.ID, UserAgent: session.UserAgent, Remember: session.Remember,
			CreatedAt: session.CreatedAt.UTC(), LastSeenAt: session.LastSeenAt.UTC(), ExpiresAt: session.ExpiresAt.UTC(),
			Current: session.ID == me.sessionID}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"sessions": views})
}

func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request, me signedIn) error {
	if err := s.users.RevokeSession(r.Context(), me.user.ID, r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
