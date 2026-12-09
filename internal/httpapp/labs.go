package httpapp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
)

const productionGameHost = "azulwithfriends.com"

// Each label of the configured Frontend API hostname must be a DNS label.
var productionClerkHost = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+` + regexp.QuoteMeta(productionGameHost) + `$`)

type LabsConfig struct {
	Enabled              bool
	PublishableKey       string
	Issuer               string
	Origin               string
	JWTKey               string
	AllowedUserIDs       string
	AllowInsecureCookies bool
}

type Labs struct {
	auth         *ClerkAuth
	host         string
	allowedUsers map[string]bool
	tipBusy      atomic.Bool
	stages       stageReceipts
	explainer    stagedExplainer
}

type labsIdentityKey struct{}

// NewLabs pins coaching to one Clerk instance and one browser origin at startup.
// A nil Labs value leaves the anonymous game independent.
func NewLabs(c LabsConfig) (*Labs, error) {
	if !c.Enabled {
		return nil, nil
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
	// Both origins have already been parsed and validated above. Labs accepts a
	// live instance only on the game's canonical host with its own Clerk domain.
	origin, _ := url.Parse(c.Origin)
	issuer, _ := url.Parse(c.Issuer)
	issuerHost := strings.ToLower(strings.TrimSuffix(issuer.Hostname(), "."))
	productionIssuer := strings.HasSuffix(issuerHost, "."+productionGameHost)
	live := strings.HasPrefix(c.PublishableKey, "pk_live_")
	if live {
		if c.Origin != "https://"+productionGameHost || len(issuer.Host) > 253 || !productionClerkHost.MatchString(issuer.Host) {
			return nil, errors.New("production Labs requires https://azulwithfriends.com and its exact HTTPS Clerk Frontend API subdomain")
		}
		if c.AllowInsecureCookies {
			return nil, errors.New("production Labs requires secure guest cookies")
		}
	} else {
		if productionIssuer {
			return nil, errors.New("the production Clerk domain requires a live publishable key")
		}
		host := origin.Hostname()
		if !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
			return nil, errors.New("development Labs requires a loopback game origin")
		}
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
	if live && len(allowed) > 1 {
		return nil, errors.New("production Labs supports only one pilot user")
	}
	return &Labs{auth: auth, host: origin.Host, allowedUsers: allowed}, nil
}

// Host is the HTTP authority received from the site's ingress. An alias must
// not serve a Labs configuration or session issued for another origin.
func (l *Labs) enabledFor(r *http.Request) bool {
	return l != nil && strings.EqualFold(r.Host, l.host)
}

func (l *Labs) requireAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !l.enabledFor(r) {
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
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), labsIdentityKey{}, identity)))
	})
}

// All private Labs endpoints belong on the protected mux, behind one guard.
// The public bootstrap supplies only what Clerk's browser SDK needs to start.
func (l *Labs) routes(site http.Handler, a *app) http.Handler {
	private := http.NewServeMux()
	private.HandleFunc("GET /api/labs", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"title": "Private Labs"})
	})
	private.HandleFunc("POST /api/labs/solo-games", a.createPrivateCoachGame)
	private.HandleFunc("GET /api/labs/matches/{match}/final-score-tip", a.finalScoreTip)
	private.HandleFunc("POST /api/labs/rooms/{id}/coach", a.liveCoach)
	private.HandleFunc("GET /api/labs/rooms/{id}/coach/stage", a.stagedCapability)
	private.HandleFunc("POST /api/labs/rooms/{id}/coach/stage", a.stageDraft)
	private.HandleFunc("POST /api/labs/rooms/{id}/coach/stage/keep", a.keepStagedDraft)
	private.HandleFunc("POST /api/labs/rooms/{id}/coach/stage/explain", a.explainStagedDraft)
	private.HandleFunc("POST /api/labs/rooms/{id}/bot-pick", a.botPick)
	private.HandleFunc("GET /api/labs/rooms/{id}/history/explain", a.explainHistoryDraft)
	protected := l.requireAccess(private)
	router := http.NewServeMux()
	router.HandleFunc("GET /api/labs/config", func(w http.ResponseWriter, r *http.Request) {
		var key string
		if l.enabledFor(r) {
			key = l.auth.PublishableKey()
		}
		writeJSON(w, http.StatusOK, struct {
			Enabled        bool   `json:"enabled"`
			PublishableKey string `json:"publishableKey,omitempty"`
		}{key != "", key})
	})
	router.Handle("/api/labs", protected)
	router.Handle("/api/labs/", protected)
	router.Handle("/", site)
	return router
}
