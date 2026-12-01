package httpapp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func clerkVerifierFixture(t *testing.T, issuer, origin, prefix string) (ClerkAuthConfig, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return ClerkAuthConfig{
		Enabled:        true,
		Issuer:         issuer,
		Origin:         origin,
		PublishableKey: prefix + base64.RawStdEncoding.EncodeToString([]byte(strings.TrimPrefix(issuer, "https://")+"$")),
		JWTKey:         string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: encoded})),
	}, key
}

func TestClerkAuthConfiguration(t *testing.T) {
	config, _ := clerkVerifierFixture(t, "https://example.clerk.accounts.dev", "http://localhost:3300", "pk_test_")
	config.JWTKey = strings.ReplaceAll(config.JWTKey, "\n", `\n`)
	if auth, err := NewClerkAuth(config); err != nil || auth.PublishableKey() != config.PublishableKey {
		t.Fatalf("development config did not enable auth: %v", err)
	}
	for _, tc := range []struct {
		name   string
		change func(*ClerkAuthConfig)
	}{
		{"missing key", func(c *ClerkAuthConfig) { c.JWTKey = "" }},
		{"invalid key format", func(c *ClerkAuthConfig) { c.JWTKey = "not public PEM" }},
		{"missing issuer", func(c *ClerkAuthConfig) { c.Issuer = "" }},
		{"issuer with path", func(c *ClerkAuthConfig) { c.Issuer += "/keys" }},
		{"unexpected issuer", func(c *ClerkAuthConfig) { c.Issuer = "https://other.clerk.accounts.dev" }},
		{"missing origin", func(c *ClerkAuthConfig) { c.Origin = "" }},
		{"wildcard origin", func(c *ClerkAuthConfig) { c.Origin = "https://*.example" }},
		{"origin with path", func(c *ClerkAuthConfig) { c.Origin = "https://game.example/my-games" }},
		{"public HTTP", func(c *ClerkAuthConfig) { c.Origin = "http://game.example" }},
		{"live key on HTTP", func(c *ClerkAuthConfig) {
			c.PublishableKey = strings.Replace(c.PublishableKey, "pk_test_", "pk_live_", 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := config
			tc.change(&changed)
			if auth, err := NewClerkAuth(changed); err == nil || auth != nil {
				t.Fatal("expected invalid configuration to leave Clerk disabled")
			}
		})
	}
	auth, err := NewClerkAuth(ClerkAuthConfig{})
	if err != nil || auth != nil || auth.PublishableKey() != "" {
		t.Fatalf("expected no provider with absent configuration: %v", err)
	}
}

func TestClerkAuthVerifySession(t *testing.T) {
	config, key := clerkVerifierFixture(t, "https://clerk.game.example", "https://game.example", "pk_live_")
	auth, err := NewClerkAuth(config)
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey := clerkVerifierFixture(t, "https://another.clerk.accounts.dev", config.Origin, "pk_test_")
	now := time.Now()
	const user = "user_2fJ5YykMko8xaGd4p1R9lMS3nvT"
	sign := func(t *testing.T, method jwt.SigningMethod, key any, changes jwt.MapClaims) string {
		t.Helper()
		claims := jwt.MapClaims{
			"iss": config.Issuer, "sub": user, "sid": "sess_2a81fMd4S", "azp": config.Origin,
			"iat": now.Add(-5 * time.Second).Unix(), "nbf": now.Add(-10 * time.Second).Unix(),
			"exp": now.Add(55 * time.Second).Unix(), "jti": "session-token-1", "v": 2, "fva": []int{0, -1},
		}
		for name, value := range changes {
			if value == nil {
				delete(claims, name)
			} else {
				claims[name] = value
			}
		}
		token := jwt.NewWithClaims(method, claims)
		token.Header["kid"] = "test-signing-key"
		token.Header["oiat"] = now.Unix()
		signed, err := token.SignedString(key)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	for _, tc := range []struct {
		name    string
		changes jwt.MapClaims
		want    ClerkIdentity
	}{
		{"ordinary session", nil, ClerkIdentity{config.Issuer, user}},
		{"another verified user", jwt.MapClaims{"sub": "user_another", "sts": "active"}, ClerkIdentity{config.Issuer, "user_another"}},
		{"missing user", jwt.MapClaims{"sub": nil}, ClerkIdentity{}},
		{"profile data cannot identify a user", jwt.MapClaims{"sub": "name@example.test", "email_verified": true}, ClerkIdentity{}},
		{"missing session ID", jwt.MapClaims{"sid": nil}, ClerkIdentity{}},
		{"incorrect session ID", jwt.MapClaims{"sid": user}, ClerkIdentity{}},
		{"missing issuer", jwt.MapClaims{"iss": nil}, ClerkIdentity{}},
		{"foreign issuer", jwt.MapClaims{"iss": "https://wrong.game.example"}, ClerkIdentity{}},
		{"missing authorized party", jwt.MapClaims{"azp": nil}, ClerkIdentity{}},
		{"incorrect authorized party", jwt.MapClaims{"azp": "https://other.game.example"}, ClerkIdentity{}},
		{"missing issuance", jwt.MapClaims{"iat": nil}, ClerkIdentity{}},
		{"future issuance", jwt.MapClaims{"iat": now.Add(time.Minute).Unix()}, ClerkIdentity{}},
		{"missing expiration", jwt.MapClaims{"exp": nil}, ClerkIdentity{}},
		{"expired", jwt.MapClaims{"exp": now.Add(-time.Second).Unix()}, ClerkIdentity{}},
		{"missing validity start", jwt.MapClaims{"nbf": nil}, ClerkIdentity{}},
		{"premature", jwt.MapClaims{"nbf": now.Add(time.Minute).Unix()}, ClerkIdentity{}},
		{"pending", jwt.MapClaims{"sts": "pending"}, ClerkIdentity{}},
		{"ended", jwt.MapClaims{"sts": "ended"}, ClerkIdentity{}},
		{"impersonation", jwt.MapClaims{"act": map[string]string{"sub": "user_admin"}}, ClerkIdentity{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, config.Origin+"/api/my-games", nil)
			req.Header.Set("Authorization", "Bearer "+sign(t, jwt.SigningMethodRS256, key, tc.changes))
			req.Header.Set("Origin", config.Origin)
			got, ok := auth.Verify(req)
			if got != tc.want || ok != (tc.want != (ClerkIdentity{})) {
				t.Fatalf("verified identity = %+v, %t, want %+v", got, ok, tc.want)
			}
		})
	}

	valid := "Bearer " + sign(t, jwt.SigningMethodRS256, key, nil)
	for _, tc := range []struct {
		name          string
		authorization []string
		origin        string
	}{
		{"cookie alone", nil, ""},
		{"wrong request origin", []string{valid}, "https://other.game.example"},
		{"duplicate authorization", []string{valid, valid}, ""},
		{"malformed authorization", []string{"Token " + valid}, ""},
		{"wrong RSA key", []string{"Bearer " + sign(t, jwt.SigningMethodRS256, otherKey, nil)}, ""},
		{"wrong algorithm", []string{"Bearer " + sign(t, jwt.SigningMethodHS256, []byte(config.JWTKey), nil)}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, config.Origin+"/api/my-games", nil)
			req.Header["Authorization"] = tc.authorization
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			req.AddCookie(&http.Cookie{Name: "__session", Value: strings.TrimPrefix(valid, "Bearer ")})
			if identity, ok := auth.Verify(req); ok || identity != (ClerkIdentity{}) {
				t.Fatalf("accepted invalid authorization: %+v", identity)
			}
		})
	}
}
