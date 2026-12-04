package httpapp

import (
	"errors"
	"net/http"
	"strings"
)

type LabsConfig struct {
	Enabled        bool
	PublishableKey string
	Issuer         string
	Origin         string
	JWTKey         string
	AllowedUserIDs string
}

type Labs struct {
	auth         *ClerkAuth
	allowedUsers map[string]bool
}

// NewLabs verifies the configured development instance once at startup. A nil
// Labs value disables this feature, leaving the anonymous game independent.
func NewLabs(c LabsConfig) (*Labs, error) {
	if !c.Enabled {
		return nil, nil
	}
	if !strings.HasPrefix(c.PublishableKey, "pk_test_") {
		return nil, errors.New("Labs requires a Clerk development publishable key")
	}
	if !validClerkOrigin(c.Origin) {
		return nil, errors.New("AZUL_LABS_ORIGIN must be an exact HTTPS origin or HTTP loopback origin")
	}
	auth, err := NewClerkAuth(ClerkAuthConfig{
		Enabled: true, PublishableKey: c.PublishableKey, Issuer: c.Issuer, Origin: c.Origin, JWTKey: c.JWTKey,
	})
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool)
	if strings.TrimSpace(c.AllowedUserIDs) != "" {
		for value := range strings.SplitSeq(c.AllowedUserIDs, ",") {
			id := strings.TrimSpace(value)
			if !clerkUserID.MatchString(id) {
				return nil, errors.New("AZUL_LABS_USER_IDS must contain comma-separated Clerk user IDs")
			}
			allowed[id] = true
		}
	}
	return &Labs{auth: auth, allowedUsers: allowed}, nil
}

func (l *Labs) requireAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if l == nil {
			problem(w, http.StatusNotFound, "Labs is unavailable.")
			return
		}
		identity, ok := l.auth.Verify(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Labs"`)
			problem(w, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		if !l.allowedUsers[identity.Subject] {
			problem(w, http.StatusForbidden, "This account does not have access to Labs.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// All private Labs endpoints belong on the protected mux, behind one guard.
// The public bootstrap supplies only what Clerk's browser SDK needs to start.
func (l *Labs) routes(site http.Handler, a *app) http.Handler {
	private := http.NewServeMux()
	private.HandleFunc("GET /api/labs", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"title": "Private Labs"})
	})
	private.HandleFunc("POST /api/labs/rooms/{id}/coach", a.liveCoach)
	private.HandleFunc("POST /api/labs/rooms/{id}/bot-pick", a.botPick)
	private.HandleFunc("GET /api/labs/rooms/{id}/history/explain", a.explainHistoryDraft)
	protected := l.requireAccess(private)
	router := http.NewServeMux()
	router.HandleFunc("GET /api/labs/config", func(w http.ResponseWriter, _ *http.Request) {
		var key string
		if l != nil {
			key = l.auth.PublishableKey()
		}
		writeJSON(w, http.StatusOK, struct {
			Enabled        bool   `json:"enabled"`
			PublishableKey string `json:"publishableKey,omitempty"`
		}{l != nil, key})
	})
	router.Handle("/api/labs", protected)
	router.Handle("/api/labs/", protected)
	router.Handle("/", site)
	return router
}
