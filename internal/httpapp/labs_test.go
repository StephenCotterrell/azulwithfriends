package httpapp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
)

const (
	labsTestIssuer = "https://example.clerk.accounts.dev"
	labsTestOrigin = "https://localhost"
	labsTestUser   = "user_2fJ5YykMko8xaGd4p1R9lMS3nvT"
)

func newLabsTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func labsTestConfig(t *testing.T, key *rsa.PrivateKey) LabsConfig {
	t.Helper()
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return LabsConfig{
		Enabled: true, Issuer: labsTestIssuer, Origin: labsTestOrigin, AllowedUserIDs: labsTestUser,
		PublishableKey: "pk_test_" + base64.RawStdEncoding.EncodeToString([]byte("example.clerk.accounts.dev$")),
		JWTKey:         string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})),
	}
}

func signLabsTestToken(t *testing.T, key *rsa.PrivateKey, changes jwt.MapClaims) string {
	t.Helper()
	now := time.Now()
	claims := jwt.MapClaims{
		"iss": labsTestIssuer, "sub": labsTestUser, "azp": labsTestOrigin, "sid": "sess_LabsTester",
		"iat": now.Add(-time.Minute).Unix(), "nbf": now.Add(-time.Minute).Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"email": "tester@example.test", "email_verified": true,
	}
	for name, value := range changes {
		if value == nil {
			delete(claims, name)
		} else {
			claims[name] = value
		}
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = "test-signing-key"
	signed, err := token.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func getLabs(t *testing.T, handler http.Handler, path, token string, guest *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, labsTestOrigin+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if guest != nil {
		req.AddCookie(guest)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestLabsRequiresVerifiedAllowlistedClerkSession(t *testing.T) {
	key := newLabsTestKey(t)
	config := labsTestConfig(t, key)
	labs, err := NewLabs(config)
	if err != nil {
		t.Fatal(err)
	}
	handler := WithWorkersAndLabs(nil, t.TempDir(), true, nil, nil, labs)
	// Every signed token in this table has the same email. Identity and the
	// allowlist must follow the verified Clerk user ID alone.
	for _, tc := range []struct {
		name    string
		changes jwt.MapClaims
		want    int
	}{
		{"allowed user", nil, http.StatusOK},
		{"verified different user", jwt.MapClaims{"sub": "user_2pK8p8nGWu3bhYnyf4w5JtwKS9P"}, http.StatusForbidden},
		{"similar user ID", jwt.MapClaims{"sub": labsTestUser + "x"}, http.StatusForbidden},
		{"missing subject", jwt.MapClaims{"sub": nil}, http.StatusUnauthorized},
		{"missing session", jwt.MapClaims{"sid": nil}, http.StatusUnauthorized},
		{"wrong issuer", jwt.MapClaims{"iss": "https://other.clerk.accounts.dev"}, http.StatusUnauthorized},
		{"missing issuer", jwt.MapClaims{"iss": nil}, http.StatusUnauthorized},
		{"unauthorized party", jwt.MapClaims{"azp": labsTestOrigin + ".example.test"}, http.StatusUnauthorized},
		{"different origin port", jwt.MapClaims{"azp": labsTestOrigin + ":8443"}, http.StatusUnauthorized},
		{"missing party", jwt.MapClaims{"azp": nil}, http.StatusUnauthorized},
		{"expired", jwt.MapClaims{"exp": time.Now().Add(-time.Hour).Unix()}, http.StatusUnauthorized},
		{"no expiration", jwt.MapClaims{"exp": nil}, http.StatusUnauthorized},
		{"missing validity start", jwt.MapClaims{"nbf": nil}, http.StatusUnauthorized},
		{"not yet valid", jwt.MapClaims{"nbf": time.Now().Add(time.Hour).Unix()}, http.StatusUnauthorized},
		{"pending session", jwt.MapClaims{"sts": "pending"}, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := signLabsTestToken(t, key, tc.changes)
			got := getLabs(t, handler, "/api/labs", token, nil)
			if got.Code != tc.want || got.Header().Get("Cache-Control") != "no-store" || len(got.Result().Cookies()) != 0 {
				t.Fatalf("Labs returned %d, cache=%q, cookies=%d; want %d with private response",
					got.Code, got.Header().Get("Cache-Control"), len(got.Result().Cookies()), tc.want)
			}
			var shell struct{ Title string }
			if err := json.Unmarshal(got.Body.Bytes(), &shell); err != nil || (shell.Title == "Private Labs") != (got.Code == http.StatusOK) {
				t.Fatalf("unexpected shell for status %d: %s", got.Code, got.Body)
			}
		})
	}
	for _, token := range []string{"", "invalid-token", signLabsTestToken(t, newLabsTestKey(t), nil)} {
		if got := getLabs(t, handler, "/api/labs", token, nil); got.Code != http.StatusUnauthorized {
			t.Errorf("missing, malformed or incorrectly signed token returned %d", got.Code)
		}
	}
	req := httptest.NewRequest("GET", labsTestOrigin+"/api/labs", nil)
	req.Header.Set("Authorization", "Bearer "+signLabsTestToken(t, key, nil))
	req.Header.Set("Origin", "https://other.example.test")
	got := httptest.NewRecorder()
	handler.ServeHTTP(got, req)
	if got.Code != http.StatusUnauthorized {
		t.Errorf("origin disagreement returned %d", got.Code)
	}
}

func TestLabsConfigurationFailsClosed(t *testing.T) {
	key := newLabsTestKey(t)
	config := labsTestConfig(t, key)
	for _, tc := range []struct {
		name   string
		change func(*LabsConfig)
	}{
		{"no verifier", func(c *LabsConfig) { c.JWTKey = "" }},
		{"missing origin", func(c *LabsConfig) { c.Origin = "" }},
		{"wildcard origin", func(c *LabsConfig) { c.Origin = "https://*.example" }},
		{"wildcard user", func(c *LabsConfig) { c.AllowedUserIDs += ",*" }},
		{"email allowlist", func(c *LabsConfig) { c.AllowedUserIDs = "tester@example.test" }},
		{"different frontend instance", func(c *LabsConfig) { c.Issuer = "https://other.clerk.accounts.dev" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := config
			tc.change(&changed)
			if labs, err := NewLabs(changed); err == nil || labs != nil {
				t.Fatalf("expected invalid config to disable Labs")
			}
		})
	}
	if labs, err := NewLabs(LabsConfig{}); err != nil || labs != nil {
		t.Fatalf("zero configuration should disable Labs: %v", err)
	}
	token := signLabsTestToken(t, key, nil)
	disabled := New(nil, t.TempDir(), true)
	if got := getLabs(t, disabled, "/api/labs", token, nil); got.Code != http.StatusNotFound {
		t.Errorf("unconfigured private Labs returned %d", got.Code)
	}
	checkConfig := func(h http.Handler, want map[string]any) {
		t.Helper()
		res := getLabs(t, h, "/api/labs/config", "", nil)
		var body map[string]any
		if res.Code != http.StatusOK || res.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(res.Body.Bytes(), &body) != nil ||
			!reflect.DeepEqual(body, want) {
			t.Fatalf("unexpected public configuration: %d %s", res.Code, res.Body)
		}
	}
	checkConfig(disabled, map[string]any{"enabled": false})
	config.AllowedUserIDs = ""
	labs, err := NewLabs(config)
	if err != nil {
		t.Fatal(err)
	}
	noInvites := WithWorkersAndLabs(nil, t.TempDir(), true, nil, nil, labs)
	checkConfig(noInvites, map[string]any{"enabled": true, "publishableKey": config.PublishableKey})
	if got := getLabs(t, noInvites, "/api/labs", token, nil); got.Code != http.StatusForbidden {
		t.Errorf("empty allowlist returned %d", got.Code)
	}
}

func TestLabsLeavesGuestGameIndependent(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	key := newLabsTestKey(t)
	labs, err := NewLabs(labsTestConfig(t, key))
	if err != nil {
		t.Fatal(err)
	}
	dist := t.TempDir()
	disabled := New(pool, dist, true)
	enabled := WithWorkersAndLabs(pool, dist, true, nil, nil, labs)
	created := sendRequest(disabled, "POST", "/api/solo-games", `{"id":"a3c3b9e3-ad7d-4ba8-b505-52a362ededca","level":"beginner"}`, nil)
	room := readGameRoom(t, created)
	guest := created.Result().Cookies()[0]
	if got := getLabs(t, enabled, "/api/labs", "", guest); got.Code != http.StatusUnauthorized {
		t.Fatalf("guest cookie gave Labs access: %d", got.Code)
	}
	if got := getLabs(t, enabled, "/api/me", signLabsTestToken(t, key, nil), nil); got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != `{"player":null}` {
		t.Fatalf("Clerk sign-in alone changed gameplay identity: %d %s", got.Code, got.Body)
	}
	for _, client := range []http.Handler{disabled, enabled} {
		lobby := sendRequest(client, "GET", "/api/lobby", "", nil)
		if lobby.Code != http.StatusOK || strings.Contains(lobby.Body.String(), "labs") {
			t.Fatalf("unexpected public lobby response: %d %s", lobby.Code, lobby.Body)
		}
	}
	path := "/api/rooms/" + room.Slug
	g := readGameRoom(t, sendRequest(enabled, "GET", path, "", guest))
	if g.YourSeat != 1 || g.Game == nil || g.Game.MatchID != room.Game.MatchID {
		t.Fatal("enabling Labs lost the guest's room")
	}
	played := readGameRoom(t, sendRequest(enabled, "POST", path+"/moves", moveBody(t, g.Game.Revision, shortRowMove(g.Game.LegalMoves)), guest))
	if played.Game.Revision <= g.Game.Revision || played.YourSeat != 1 {
		t.Fatal("existing guest could not play with Labs enabled")
	}
}

func TestLabsAndMyGamesFlagsAreIndependent(t *testing.T) {
	config := labsTestConfig(t, newLabsTestKey(t))
	labs, err := NewLabs(config)
	if err != nil {
		t.Fatal(err)
	}
	clerk := labs.auth
	for _, tc := range []struct {
		name                  string
		accounts              *ClerkAuth
		labs                  *Labs
		wantAccount, wantLabs int
	}{
		{"neither", nil, nil, http.StatusNotFound, http.StatusNotFound},
		{"accounts only", clerk, nil, http.StatusUnauthorized, http.StatusNotFound},
		{"labs only", nil, labs, http.StatusNotFound, http.StatusUnauthorized},
		{"both", clerk, labs, http.StatusUnauthorized, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := WithAccountsAndLabs(nil, t.TempDir(), true, nil, nil, tc.accounts, tc.labs)
			for _, check := range []struct {
				path string
				want int
			}{
				{"/api/my-games/account", tc.wantAccount},
				{"/api/labs", tc.wantLabs},
			} {
				if got := getLabs(t, handler, check.path, "", nil); got.Code != check.want {
					t.Fatalf("%s returned %d, want %d", check.path, got.Code, check.want)
				}
			}
		})
	}
}
