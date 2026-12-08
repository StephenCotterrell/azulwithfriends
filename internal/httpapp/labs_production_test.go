package httpapp

import (
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/StephenCotterrell/azulwithfriends/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
)

const (
	labsLiveFixtureOrigin = "https://azulwithfriends.com"
	labsLiveFixtureIssuer = "https://accounts.azulwithfriends.com"
)

func labsKeyForIssuer(prefix, issuer string) string {
	return prefix + base64.RawStdEncoding.EncodeToString([]byte(strings.TrimPrefix(issuer, "https://")+"$"))
}

func TestLabsProductionConfiguration(t *testing.T) {
	config := labsTestConfig(t, newLabsTestKey(t))
	for _, tc := range []struct {
		name, prefix, issuer, origin string
		insecure, valid              bool
	}{
		{"live site", "pk_live_", labsLiveFixtureIssuer, labsLiveFixtureOrigin, false, true},
		{"local development HTTP", "pk_test_", labsTestIssuer, "http://localhost:8080", true, true},
		{"live with insecure cookies", "pk_live_", labsLiveFixtureIssuer, labsLiveFixtureOrigin, true, false},
		{"live on alternate origin", "pk_live_", labsLiveFixtureIssuer, "https://www.azulwithfriends.com", false, false},
		{"live origin with port", "pk_live_", labsLiveFixtureIssuer, labsLiveFixtureOrigin + ":443", false, false},
		{"live key for development issuer", "pk_live_", labsTestIssuer, labsLiveFixtureOrigin, false, false},
		{"apex issuer", "pk_live_", labsLiveFixtureOrigin, labsLiveFixtureOrigin, false, false},
		{"issuer on different domain", "pk_live_", "https://accounts.azulwithfriends.com.example", labsLiveFixtureOrigin, false, false},
		{"issuer with port", "pk_live_", labsLiveFixtureIssuer + ":443", labsLiveFixtureOrigin, false, false},
		{"issuer with trailing dot", "pk_live_", labsLiveFixtureIssuer + ".", labsLiveFixtureOrigin, false, false},
		{"issuer with uppercase label", "pk_live_", "https://Accounts.azulwithfriends.com", labsLiveFixtureOrigin, false, false},
		{"issuer with empty subdomain", "pk_live_", "https://.azulwithfriends.com", labsLiveFixtureOrigin, false, false},
		{"issuer with empty label", "pk_live_", "https://accounts..azulwithfriends.com", labsLiveFixtureOrigin, false, false},
		{"local development HTTPS", "pk_test_", labsTestIssuer, "https://localhost:4190", false, true},
		{"development on hosted alias", "pk_test_", labsTestIssuer, "https://azul-preview.example.test", false, false},
		{"development on live origin", "pk_test_", labsTestIssuer, labsLiveFixtureOrigin, false, false},
		{"development with live issuer", "pk_test_", labsLiveFixtureIssuer, labsTestOrigin, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := config
			c.Issuer, c.Origin, c.AllowInsecureCookies = tc.issuer, tc.origin, tc.insecure
			c.PublishableKey = labsKeyForIssuer(tc.prefix, tc.issuer)
			labs, err := NewLabs(c)
			if (err == nil) != tc.valid || (labs != nil) != tc.valid {
				t.Fatalf("enabled=%t, err=%v; want enabled=%t", labs != nil, err, tc.valid)
			}
		})
	}
	config.Issuer, config.Origin = labsLiveFixtureIssuer, labsLiveFixtureOrigin
	config.PublishableKey = labsKeyForIssuer("pk_live_", config.Issuer)
	config.AllowedUserIDs = "user_TestOwner,user_SecondUser"
	if labs, err := NewLabs(config); err == nil || labs != nil {
		t.Fatal("production Labs accepted more than one pilot identity")
	}
	config.AllowedUserIDs = labsTestUser
	config.PublishableKey = labsKeyForIssuer("pk_live_", "https://different.azulwithfriends.com")
	if labs, err := NewLabs(config); err == nil || labs != nil {
		t.Fatal("accepted a live publishable key for a different issuer")
	}
}

// Exercise the real handler in memory. Set the authority as received at
// ingress, independently from the browser Origin and the token's azp.
func labsBrowserAt(site http.Handler, host, origin, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host, r.URL.Host = host, host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		site.ServeHTTP(w, r)
	})
}

func TestLabsProductionCoachingAuthorization(t *testing.T) {
	pool := openTestDB(t, dbtest.IsolatedDSN(t))
	key, devKey := newLabsTestKey(t), newLabsTestKey(t)
	c := labsTestConfig(t, key)
	c.Issuer, c.Origin, c.PublishableKey = labsLiveFixtureIssuer, labsLiveFixtureOrigin, labsKeyForIssuer("pk_live_", labsLiveFixtureIssuer)
	labs, err := NewLabs(c)
	if err != nil {
		t.Fatal(err)
	}
	site := WithWorkersAndLabs(pool, t.TempDir(), true, nil, nil, labs)
	sign := func(k *rsa.PrivateKey, changes jwt.MapClaims) string {
		claims := jwt.MapClaims{"iss": c.Issuer, "azp": c.Origin}
		for name, value := range changes {
			claims[name] = value
		}
		return signLabsTestToken(t, k, claims)
	}
	token := sign(key, nil)
	const host = "azulwithfriends.com"
	guest := labsBrowserAt(site, host, c.Origin, "")
	created := sendRequest(guest, "POST", "/api/solo-games", `{"id":"9cffa716-733d-4ac8-ac29-205ee5d795f4","level":"beginner"}`, nil)
	room := readGameRoom(t, created)
	owner := created.Result().Cookies()[0]
	stranger := sendRequest(guest, "POST", "/api/session/guest", "{}", nil).Result().Cookies()[0]
	path, body := labsCoachRoomPath("/api/rooms/"+room.Slug)+"/coach", liveCoachBody(t, room.Game, nil)
	before := storedRoomAndHistory(t, pool, room.ID)
	for _, tc := range []struct {
		name, host, origin, token string
		seat                      *http.Cookie
		want                      int
	}{
		{"allowlisted seated player", host, c.Origin, token, owner, 200},
		{"guest only", host, c.Origin, "", owner, 401},
		{"uninvited account", host, c.Origin, sign(key, jwt.MapClaims{"sub": "user_AnotherUser"}), owner, 403},
		{"no seat", host, c.Origin, token, nil, 403},
		{"other guest", host, c.Origin, token, stranger, 403},
		{"missing signed origin", host, "", sign(key, jwt.MapClaims{"azp": nil}), owner, 401},
		{"wrong signed origin", host, "", sign(key, jwt.MapClaims{"azp": labsTestOrigin}), owner, 401},
		{"wrong browser Origin", host, labsTestOrigin, token, owner, 401},
		{"missing issuer", host, "", sign(key, jwt.MapClaims{"iss": nil}), owner, 401},
		{"different issuer", host, "", sign(key, jwt.MapClaims{"iss": "https://other.azulwithfriends.com"}), owner, 401},
		{"different signer", host, "", sign(devKey, nil), owner, 401},
		{"development session", host, "", signLabsTestToken(t, devKey, nil), owner, 401},
		{"wrong host despite correct Origin", "alias.example.test", c.Origin, token, owner, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := sendRequest(labsBrowserAt(site, tc.host, tc.origin, tc.token), "POST", path, body, tc.seat)
			if got.Code != tc.want {
				t.Fatalf("coaching returned %d, want %d: %s", got.Code, tc.want, got.Body)
			}
			if tc.want == http.StatusOK {
				var hint liveCoachResponse
				if err := json.Unmarshal(got.Body.Bytes(), &hint); err != nil || hint.MatchID != room.Game.MatchID || hint.Revision != room.Game.Revision {
					t.Fatal("coaching did not return the seated guest's live position")
				}
			}
		})
	}
	if before != storedRoomAndHistory(t, pool, room.ID) {
		t.Fatal("coaching requests changed the room or its replay")
	}
	devLabs, err := NewLabs(labsTestConfig(t, devKey))
	if err != nil {
		t.Fatal(err)
	}
	devSite := WithWorkersAndLabs(pool, t.TempDir(), true, nil, nil, devLabs)
	if got := getLabs(t, devSite, "/api/labs", token, nil); got.Code != http.StatusUnauthorized {
		t.Fatalf("development Labs accepted a live session: %d", got.Code)
	}

	// Same-origin GETs commonly omit Origin. Neither a signed token nor its
	// correct azp should enable Labs if the HTTP authority is a site alias.
	for _, authority := range []string{host, "alias.example.test", host + ":8443"} {
		client := labsBrowserAt(site, authority, "", token)
		enabled := authority == host
		config := sendRequest(client, "GET", "/api/labs/config", "", nil)
		wantConfig := map[string]any{"enabled": enabled}
		if enabled {
			wantConfig["publishableKey"] = c.PublishableKey
		}
		var public map[string]any
		if config.Code != http.StatusOK || json.Unmarshal(config.Body.Bytes(), &public) != nil || !reflect.DeepEqual(public, wantConfig) {
			t.Fatalf("%s served the wrong Labs bootstrap: %d %s", authority, config.Code, config.Body)
		}
		want := http.StatusNotFound
		if enabled {
			want = http.StatusOK
		}
		if got := sendRequest(client, "GET", "/api/labs", "", nil); got.Code != want {
			t.Fatalf("%s returned %d for signed GET without Origin, want %d", authority, got.Code, want)
		}
	}
}
