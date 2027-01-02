package auth

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"gowave/internal/database"
)

type identityTransport func(*http.Request) *http.Response

func (f identityTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func TestOAuthRequiresVerifiedPrimaryEmailAndSingleUseState(t *testing.T) {
	db := securityDB(t)
	h := NewOAuthHandler(db, "private-secret-at-least-32-characters", 12, "/panel/")
	settings := `{"github":{"enabled":true,"withPkce":true,"clientId":"panel","clientSecret":"test","allowedEmails":["Admin@example.org"]}}`
	if err := db.Model(&database.PanelSetting{}).Where("id=1").Update("oauth2_settings", settings).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		email             string
		primary, verified bool
		status            int
	}{
		{"other@example.org", true, true, 403}, {"admin@example.org", false, true, 403}, {"admin@example.org", true, false, 403}, {"admin@example.org", true, true, 200},
	} {
		w := httptest.NewRecorder()
		h.Authorize(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"provider":"github"}`)))
		endpoint := authorizationURL(t, w)
		state := endpoint.Query().Get("state")
		if endpoint.Query().Get("code_challenge") == "" {
			t.Fatal("missing PKCE challenge")
		}
		h.client.Transport = identityTransport(func(r *http.Request) *http.Response {
			var body string
			switch r.URL.String() {
			case "https://github.com/login/oauth/access_token":
				if r.FormValue("code_verifier") == "" || r.FormValue("code") != "test-code" {
					t.Error("missing verifier or code")
				}
				body = `{"access_token":"test-access","token_type":"bearer"}`
			case "https://api.github.com/user/emails":
				if r.Header.Get("Authorization") != "Bearer test-access" {
					t.Error("wrong bearer token")
				}
				body = fmt.Sprintf(`[{"email":%q,"primary":%t,"verified":%t}]`, tc.email, tc.primary, tc.verified)
			default:
				t.Errorf("unexpected request %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
		})
		for _, want := range []int{tc.status, 401} {
			body := fmt.Sprintf(`{"provider":"github","code":"test-code","state":%q}`, state)
			w := httptest.NewRecorder()
			h.Callback(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
			if w.Code != want || (want == 200) != strings.Contains(w.Body.String(), "accessToken") {
				t.Errorf("%+v: status %d, want %d", tc, w.Code, want)
			}
		}
	}
}

func TestOAuthProviderEndpoints(t *testing.T) {
	db := securityDB(t)
	h := NewOAuthHandler(db, "private-secret-at-least-32-characters", 12, "/panel/")
	settings := `{
		"generic":{"enabled":true,"clientId":"panel","clientSecret":"test","authorizationUrl":"https://login.test/auth","tokenUrl":"http://login.test/token"},
		"keycloak":{"enabled":true,"clientId":"panel","clientSecret":"test","frontendDomain":"panel.test/","keycloakDomain":"login.test","realm":"a/b"},
		"telegram":{"enabled":true,"clientId":"panel","clientSecret":"test"},
		"pocketid":{"enabled":true,"clientId":"panel","clientSecret":"test","plainDomain":"login.test"}
	}`
	if err := db.Model(&database.PanelSetting{}).Where("id=1").Update("oauth2_settings", settings).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		provider, endpoint string
		pkce               bool
	}{
		{"generic", "", false},
		{"github", "", false},
		{"keycloak", "https://login.test/realms/a%2Fb/protocol/openid-connect/auth", true},
		{"telegram", "https://oauth.telegram.org/auth", true},
		{"pocketid", "https://login.test/authorize", false},
	} {
		w := httptest.NewRecorder()
		h.Authorize(w, httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"provider":%q}`, tc.provider))))
		if tc.endpoint == "" {
			if w.Code != 403 {
				t.Errorf("%s: expected refusal, got %d", tc.provider, w.Code)
			}
			continue
		}
		u := authorizationURL(t, w)
		q := u.Query()
		u.RawQuery = ""
		if u.String() != tc.endpoint || q.Get("nonce") == "" || (q.Get("code_challenge") != "") != tc.pkce {
			t.Errorf("%s: unexpected authorization URL %s", tc.provider, u.String())
		}
		if tc.provider == "keycloak" && q.Get("redirect_uri") != "https://panel.test/panel/auth/oauth2/callback/keycloak" {
			t.Errorf("redirect: %s", q.Get("redirect_uri"))
		}
	}
}

func TestGenericOAuthRejectsUntrustedIssuersBeforeDiscovery(t *testing.T) {
	db := securityDB(t)
	h := NewOAuthHandler(db, "private-secret-at-least-32-characters", 12, "/")
	settings := `{"generic":{"enabled":true,"clientId":"panel","clientSecret":"test","authorizationUrl":"https://login.test/auth","tokenUrl":"https://login.test/token"}}`
	if err := db.Model(&database.PanelSetting{}).Where("id=1").Update("oauth2_settings", settings).Error; err != nil {
		t.Fatal(err)
	}
	for _, claims := range []string{"{", `{"iss":"https://other.test"}`, `{"iss":"http://login.test"}`, `{"iss":"https://login.test:8443"}`} {
		w := httptest.NewRecorder()
		h.Authorize(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"provider":"generic"}`)))
		u := authorizationURL(t, w)
		requests := 0
		h.client.Transport = identityTransport(func(r *http.Request) *http.Response {
			requests++
			if r.URL.String() != "https://login.test/token" {
				t.Errorf("unexpected discovery request for %s: %s", claims, r.URL)
			}
			body := fmt.Sprintf(`{"access_token":"access","id_token":"header.%s.signature"}`, base64.RawURLEncoding.EncodeToString([]byte(claims)))
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
		})
		w = httptest.NewRecorder()
		body := fmt.Sprintf(`{"provider":"generic","state":%q,"code":"code"}`, u.Query().Get("state"))
		h.Callback(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if w.Code != 403 || requests != 1 {
			t.Errorf("%s: got %d after %d requests", claims, w.Code, requests)
		}
	}
}

func authorizationURL(t *testing.T, w *httptest.ResponseRecorder) *url.URL {
	t.Helper()
	var result struct {
		Response struct{ AuthorizationURL string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(w.Body)
	}
	u, err := url.Parse(result.Response.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("state") == "" {
		t.Fatal("missing OAuth state")
	}
	return u
}
