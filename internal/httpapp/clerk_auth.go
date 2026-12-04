package httpapp

import (
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

type ClerkAuthConfig struct {
	Enabled        bool
	PublishableKey string
	Issuer         string
	Origin         string
	JWTKey         string
}

type ClerkAuth struct {
	publishableKey string
	origin         string
	parser         *jwt.Parser
	publicKey      *rsa.PublicKey
}

type ClerkIdentity struct {
	Issuer  string
	Subject string
}

var (
	clerkUserID    = regexp.MustCompile(`^user_[a-zA-Z0-9_-]+$`)
	clerkSessionID = regexp.MustCompile(`^sess_[a-zA-Z0-9_-]+$`)
)

// NewClerkAuth loads the public verification key without contacting Clerk.
// A disabled provider leaves anonymous game and history routes independent.
func NewClerkAuth(c ClerkAuthConfig) (*ClerkAuth, error) {
	if !c.Enabled {
		return nil, nil
	}
	if !strings.HasPrefix(c.Issuer, "https://") || !validClerkOrigin(c.Issuer) {
		return nil, errors.New("CLERK_ISSUER must be an exact HTTPS Clerk Frontend API origin")
	}
	if !validClerkOrigin(c.Origin) {
		return nil, errors.New("AZUL_MY_GAMES_ORIGIN must be an exact HTTPS origin or HTTP loopback origin")
	}
	// The publishable key encodes the Frontend API hostname followed by '$'.
	prefix := "pk_test_"
	if strings.HasPrefix(c.PublishableKey, "pk_live_") {
		prefix = "pk_live_"
		if !strings.HasPrefix(c.Origin, "https://") {
			return nil, errors.New("a live Clerk publishable key requires an HTTPS application origin")
		}
	}
	host := []byte(strings.TrimPrefix(c.Issuer, "https://") + "$")
	if c.PublishableKey != prefix+base64.RawStdEncoding.EncodeToString(host) &&
		c.PublishableKey != prefix+base64.StdEncoding.EncodeToString(host) {
		return nil, errors.New("CLERK_PUBLISHABLE_KEY must match CLERK_ISSUER")
	}
	key, err := jwt.ParseRSAPublicKeyFromPEM([]byte(strings.ReplaceAll(c.JWTKey, `\n`, "\n")))
	if err != nil || key.N.BitLen() < 2048 {
		return nil, errors.New("CLERK_JWT_KEY must be an RSA public key of at least 2048 bits in PEM format")
	}
	return &ClerkAuth{
		publishableKey: c.PublishableKey,
		origin:         c.Origin,
		parser: jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(c.Issuer),
			jwt.WithExpirationRequired(), jwt.WithNotBeforeRequired(), jwt.WithIssuedAt(), jwt.WithStrictDecoding()),
		publicKey: key,
	}, nil
}

func validClerkOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || raw != u.Scheme+"://"+u.Host || strings.Contains(u.Host, "*") {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()))
}

func (a *ClerkAuth) PublishableKey() string {
	if a == nil {
		return ""
	}
	return a.publishableKey
}

type clerkSession struct {
	jwt.RegisteredClaims
	AuthorizedParty string          `json:"azp"`
	SessionID       string          `json:"sid"`
	Status          *string         `json:"sts"`
	Actor           json.RawMessage `json:"act"`
}

// Verify accepts the token sent by the same-origin Clerk client. The verified
// subject and issuer come only from the signed session, independent of guest cookies.
func (a *ClerkAuth) Verify(r *http.Request) (ClerkIdentity, bool) {
	if a == nil {
		return ClerkIdentity{}, false
	}
	if origins := r.Header.Values("Origin"); len(origins) != 0 && (len(origins) != 1 || origins[0] != a.origin) {
		return ClerkIdentity{}, false
	}
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 {
		return ClerkIdentity{}, false
	}
	scheme, value, ok := strings.Cut(headers[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || value == "" {
		return ClerkIdentity{}, false
	}
	var claims clerkSession
	_, err := a.parser.ParseWithClaims(value, &claims, func(*jwt.Token) (any, error) { return a.publicKey, nil })
	if err != nil || claims.AuthorizedParty != a.origin || !clerkUserID.MatchString(claims.Subject) ||
		!clerkSessionID.MatchString(claims.SessionID) || claims.IssuedAt == nil || !claims.ExpiresAt.After(claims.IssuedAt.Time) ||
		(claims.Status != nil && *claims.Status != "active") || len(claims.Actor) != 0 {
		return ClerkIdentity{}, false
	}
	return ClerkIdentity{Issuer: claims.Issuer, Subject: claims.Subject}, true
}
