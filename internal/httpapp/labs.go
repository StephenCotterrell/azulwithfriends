package httpapp

import (
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/golang-jwt/jwt/v5"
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
	publishableKey string
	origin         string
	parser         *jwt.Parser
	publicKey      *rsa.PublicKey
	allowedUsers   map[string]bool
}

var (
	clerkUserID    = regexp.MustCompile(`^user_[a-zA-Z0-9_-]+$`)
	clerkSessionID = regexp.MustCompile(`^sess_[a-zA-Z0-9_-]+$`)
)

// NewLabs verifies the configured development instance once at startup. A nil
// Labs value disables this feature, leaving the anonymous game independent.
func NewLabs(c LabsConfig) (*Labs, error) {
	if !c.Enabled {
		return nil, nil
	}
	if !strings.HasPrefix(c.Issuer, "https://") || !validLabsOrigin(c.Issuer) {
		return nil, errors.New("CLERK_ISSUER must be an exact Clerk development Frontend API origin")
	}
	// A development publishable key encodes its Frontend API hostname and '$'.
	host := []byte(strings.TrimPrefix(c.Issuer, "https://") + "$")
	if c.PublishableKey != "pk_test_"+base64.RawStdEncoding.EncodeToString(host) && c.PublishableKey != "pk_test_"+base64.StdEncoding.EncodeToString(host) {
		return nil, errors.New("CLERK_PUBLISHABLE_KEY must match the configured development issuer")
	}
	if !validLabsOrigin(c.Origin) {
		return nil, errors.New("AZUL_LABS_ORIGIN must be an exact HTTPS origin or HTTP loopback origin")
	}
	key, err := jwt.ParseRSAPublicKeyFromPEM([]byte(strings.ReplaceAll(c.JWTKey, `\n`, "\n")))
	if err != nil || key.N.BitLen() < 2048 {
		return nil, errors.New("CLERK_JWT_KEY must be an RSA public key of at least 2048 bits in PEM format")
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
	return &Labs{
		publishableKey: c.PublishableKey, origin: c.Origin, publicKey: key, allowedUsers: allowed,
		parser: jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(c.Issuer),
			jwt.WithExpirationRequired(), jwt.WithNotBeforeRequired()),
	}, nil
}

func validLabsOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || raw != u.Scheme+"://"+u.Host || strings.Contains(u.Host, "*") {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))
}

type labsSession struct {
	jwt.RegisteredClaims
	AuthorizedParty string `json:"azp"`
	SessionID       string `json:"sid"`
	Status          string `json:"sts"`
}

// verifiedUser accepts a session token explicitly sent by Clerk's signed-in
// frontend. Neither the guest cookie nor request-supplied profile data enters
// this identity check.
func (l *Labs) verifiedUser(r *http.Request) string {
	if origins := r.Header.Values("Origin"); len(origins) != 0 && (len(origins) != 1 || origins[0] != l.origin) {
		return ""
	}
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 {
		return ""
	}
	scheme, value, ok := strings.Cut(headers[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || value == "" {
		return ""
	}
	var claims labsSession
	_, err := l.parser.ParseWithClaims(value, &claims, func(*jwt.Token) (any, error) { return l.publicKey, nil })
	if err != nil || claims.AuthorizedParty != l.origin || !clerkUserID.MatchString(claims.Subject) || !clerkSessionID.MatchString(claims.SessionID) ||
		(claims.Status != "" && claims.Status != "active") {
		return ""
	}
	return claims.Subject
}

func (l *Labs) requireAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if l == nil {
			problem(w, http.StatusNotFound, "Labs is unavailable.")
			return
		}
		id := l.verifiedUser(r)
		if id == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Labs"`)
			problem(w, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		if !l.allowedUsers[id] {
			problem(w, http.StatusForbidden, "This account does not have access to Labs.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// All private Labs endpoints belong on the protected mux, behind one guard.
// The public bootstrap supplies only what Clerk's browser SDK needs to start.
func (l *Labs) routes(site http.Handler) http.Handler {
	private := http.NewServeMux()
	private.HandleFunc("GET /api/labs", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"title": "Private Labs"})
	})
	protected := l.requireAccess(private)
	router := http.NewServeMux()
	router.HandleFunc("GET /api/labs/config", func(w http.ResponseWriter, _ *http.Request) {
		var key string
		if l != nil {
			key = l.publishableKey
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
