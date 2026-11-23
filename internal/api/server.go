package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/users"
)

type Settings struct {
	SecureCookie   bool
	FraudTimeLimit time.Duration
	FraudFallback  string
	HoldExpiry     time.Duration
}

type Server struct {
	users    *users.Service
	ledger   *ledger.Service
	rules    *fraud.Rules
	logger   *slog.Logger
	settings Settings
}

func New(people *users.Service, money *ledger.Service, rules *fraud.Rules, logger *slog.Logger, settings Settings) *Server {
	return &Server{users: people, ledger: money, rules: rules, logger: logger, settings: settings}
}

func (s *Server) Handler() http.Handler {
	router := chi.NewRouter()
	router.Use(middleware.Recoverer)
	router.Use(s.sameSiteOnly)
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "there is no endpoint at "+r.URL.Path)
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", r.URL.Path+" doesn't accept "+r.Method)
	})

	router.Route("/v1", func(r chi.Router) {
		r.Get("/currencies", s.handle(s.currencies))
		r.Post("/sign-up", s.handle(s.signUp))
		r.Post("/sign-in", s.handle(s.signIn))

		r.Group(func(r chi.Router) {
			r.Use(s.signedInOnly)

			r.Post("/sign-out", s.handleUser(s.signOut))
			r.Route("/me", func(r chi.Router) {
				r.Get("/", s.handleUser(s.me))
				r.Put("/", s.handleUser(s.updateProfile))
				r.Post("/password", s.handleUser(s.changePassword))
				r.Get("/sessions", s.handleUser(s.sessions))
				r.Post("/sessions/{id}/revoke", s.handleUser(s.revokeSession))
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
			})
		})
	})
	return router
}

type signedIn struct {
	user      users.User
	sessionID string
}

type signedInKey struct{}

func (s *Server) sameSiteOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Header.Get("X-Requested-With") == "" {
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

func (s *Server) adminOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !currentUser(r).user.IsAdmin {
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
