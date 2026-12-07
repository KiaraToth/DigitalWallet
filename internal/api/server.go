package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"digitalwallet/internal/apikeys"
	"digitalwallet/internal/fraud"
	"digitalwallet/internal/health"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/metrics"
	"digitalwallet/internal/users"
)

type Settings struct {
	SecureCookie   bool
	FraudTimeLimit time.Duration
	FraudFallback  string
	HoldExpiry     time.Duration

	// All three are optional.
	Metrics    *metrics.Metrics
	Health     *health.Monitor
	GrafanaURL *url.URL
}

type Server struct {
	users    *users.Service
	keys     *apikeys.Service
	ledger   *ledger.Service
	rules    *fraud.Rules
	logger   *slog.Logger
	settings Settings
}

func New(people *users.Service, keys *apikeys.Service, money *ledger.Service, rules *fraud.Rules, logger *slog.Logger, settings Settings) *Server {
	return &Server{users: people, keys: keys, ledger: money, rules: rules, logger: logger, settings: settings}
}

func (s *Server) Handler() http.Handler {
	router := chi.NewRouter()
	router.Use(s.instrument)
	router.Use(middleware.Recoverer)
	router.Use(browserSafety)
	router.Use(s.sameSiteOnly)
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "there is no endpoint at "+r.URL.Path)
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", r.URL.Path+" doesn't accept "+r.Method)
	})

	router.Route("/v1", func(r chi.Router) {
		r.Get("/health", s.handle(s.health))
		r.Get("/currencies", s.handle(s.currencies))
		r.Post("/sign-up", s.handle(s.signUp))
		r.Post("/sign-in", s.handle(s.signIn))

		r.Group(func(r chi.Router) {
			r.Use(s.signedInOnly)

			r.With(s.sessionOnly).Post("/sign-out", s.handleUser(s.signOut))
			r.Route("/me", func(r chi.Router) {
				r.Get("/", s.handleUser(s.me))

				r.Group(func(r chi.Router) {
					r.Use(s.sessionOnly)

					r.Put("/", s.handleUser(s.updateProfile))
					r.Post("/password", s.handleUser(s.changePassword))
					r.Get("/sessions", s.handleUser(s.sessions))
					r.Post("/sessions/{id}/revoke", s.handleUser(s.revokeSession))
					r.Get("/api-keys", s.handleUser(s.apiKeys))
					r.Post("/api-keys", s.handleUser(s.createAPIKey))
					r.Post("/api-keys/{id}/revoke", s.handleUser(s.revokeAPIKey))
				})
			})
			r.Route("/wallets", func(r chi.Router) {
				r.Get("/", s.handleUser(s.wallets))
				r.Post("/", s.handleUser(s.openWallet))
				r.Delete("/{id}", s.handleUser(s.closeWallet))
				r.Get("/{id}/transfers", s.handleUser(s.walletHistory))
				r.Post("/{id}/top-ups", s.handleUser(s.topUp))
				r.Post("/{id}/withdrawals", s.handleUser(s.withdraw))
			})
			r.Get("/overview", s.handleUser(s.overview))
			r.Get("/transfers", s.handleUser(s.history))
			r.Post("/transfers", s.handleUser(s.send))

			r.Group(func(r chi.Router) {
				r.Use(s.adminOnly)

				r.Route("/rules", func(r chi.Router) {
					r.Get("/", s.handleUser(s.listRules))
					r.Post("/", s.handleUser(s.saveRule))
					r.Post("/test", s.handleUser(s.testRule))
					r.Put("/{rule_id}", s.handleUser(s.saveRule))
					r.Get("/{rule_id}/history", s.handleUser(s.ruleHistory))
					r.Post("/{rule_id}/disable", s.handleUser(s.disableRule))
				})
				r.Get("/decisions", s.handleUser(s.decisions))
				r.Post("/decisions/{id}/replay", s.handleUser(s.replay))
				r.Route("/holds", func(r chi.Router) {
					r.Get("/", s.handleUser(s.holds))
					r.Post("/{id}/approve", s.handleUser(s.approveHold))
					r.Post("/{id}/decline", s.handleUser(s.declineHold))
				})
				r.Put("/currencies/{code}", s.handleUser(s.setRate))
				r.Get("/admin/health", s.handleUser(s.adminHealth))
			})
		})
	})

	router.Route("/grafana", func(r chi.Router) {
		r.Use(s.signedInOnly, s.adminOnly)
		grafana := s.grafana()
		r.Handle("/", grafana)
		r.Handle("/*", grafana)
	})
	return router
}

// signedIn is who made the request: a browser session (sessionID) or an API key (keyID and its scope).
type signedIn struct {
	user      users.User
	sessionID string
	keyID     string
	keyScope  string
}

type signedInKey struct{}

// browserSafety tells browsers not to guess a content type (so a JSON answer is never run as a page), to show our pages in a frame only inside this site (the Health page frames Grafana, which is served from here) and not to send the address of our pages to other sites.
func browserSafety(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/grafana/") {
			header := w.Header()
			header.Set("X-Content-Type-Options", "nosniff")
			header.Set("X-Frame-Options", "SAMEORIGIN")
			header.Set("Referrer-Policy", "same-origin")
		}
		next.ServeHTTP(w, r)
	})
}

// sameSiteOnly requires X-Requested-With on cookie-authenticated writes, because a forged page cannot add it. Grafana's own pages post without it, so /grafana/ is exempt (the session cookie and the admin check still guard it).
func (s *Server) sameSiteOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Header.Get("X-Requested-With") == "" && !bearer(r) &&
			!strings.HasPrefix(r.URL.Path, "/grafana/") {
			s.fail(w, r, errCrossSite)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) signedInOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		me, err := s.signedIn(r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), signedInKey{}, me)))
	})
}

func (s *Server) sessionOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if currentUser(r).keyID != "" {
			s.fail(w, r, errSessionNeeded)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// adminOnly needs admin rights now (checked again on every request, so revoking them takes effect at once) and, for an API key, the admin scope.
func (s *Server) adminOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		me := currentUser(r)
		if !me.user.IsAdmin || (me.keyID != "" && me.keyScope != apikeys.Admin) {
			s.fail(w, r, errNotAdmin)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func currentUser(r *http.Request) signedIn {
	me, _ := r.Context().Value(signedInKey{}).(signedIn)
	return me
}

func (s *Server) handle(handler func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := handler(w, r); err != nil {
			s.fail(w, r, err)
		}
	}
}

func (s *Server) handleUser(handler func(http.ResponseWriter, *http.Request, signedIn) error) http.HandlerFunc {
	return s.handle(func(w http.ResponseWriter, r *http.Request) error {
		return handler(w, r, currentUser(r))
	})
}
