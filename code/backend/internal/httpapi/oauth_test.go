package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"todoapp/internal/auth"
	"todoapp/internal/httpapi"
)

const appCallback = "http://app.test/auth/callback"

// fakeProvider stands in for Google. The code it receives decides the
// person: "denied" fails the exchange, "unverified" has an unverified email.
type fakeProvider struct{}

func (fakeProvider) Name() string { return "google" }

func (fakeProvider) AuthCodeURL(state, challenge, redirectURI string) string {
	return "https://provider.test/auth?" + url.Values{"state": {state}, "redirect_uri": {redirectURI}}.Encode()
}

func (fakeProvider) Exchange(_ context.Context, code, verifier, _ string) (auth.Profile, error) {
	if code == "denied" || verifier == "" {
		return auth.Profile{}, errors.New("exchange failed")
	}
	return auth.Profile{
		Provider: "google", Subject: "sub-" + code, Email: code + "@example.com",
		EmailVerified: code != "unverified", Name: code,
	}, nil
}

// noRedirects is a client that returns redirects instead of following them.
func noRedirects() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// startLogin runs the authorize step and returns the state and the cookie.
func startLogin(t *testing.T, e *env, redirect string) (state string, cookie *http.Cookie) {
	t.Helper()
	u := e.srv.URL + httpapi.Prefix + "/auth/oauth/google/authorize?redirect_uri=" + url.QueryEscape(redirect)
	resp, err := noRedirects().Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: status %d", resp.StatusCode)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Host != "provider.test" || loc.Query().Get("redirect_uri") != "http://api.test/api/v1/auth/oauth/google/callback" {
		t.Fatalf("authorize redirected to %s", loc)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "oauth_login" {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("login cookie flags: %+v", c)
			}
			return loc.Query().Get("state"), c
		}
	}
	t.Fatal("no login cookie")
	return "", nil
}

func callback(t *testing.T, e *env, cookie *http.Cookie, query url.Values) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+httpapi.Prefix+"/auth/oauth/google/callback?"+query.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := noRedirects().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// fragment returns the parsed fragment of a redirect to the frontend.
func fragment(t *testing.T, resp *http.Response) url.Values {
	t.Helper()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("callback: status %d, want 302", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	target, frag, ok := strings.Cut(loc, "#")
	if !ok || target != appCallback {
		t.Fatalf("callback redirected to %q", loc)
	}
	if resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Error("missing Referrer-Policy: no-referrer")
	}
	v, err := url.ParseQuery(frag)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestOAuthBrowserFlow(t *testing.T) {
	e := newEnv(t)
	state, cookie := startLogin(t, e, appCallback)

	v := fragment(t, callback(t, e, cookie, url.Values{"state": {state}, "code": {"carol"}}))
	if v.Get("token_type") != "Bearer" || v.Get("token_id") == "" || v.Get("expires_in") != "900" {
		t.Fatalf("fragment = %v", v)
	}
	r := e.do("GET", "/users/me", v.Get("access_token"), nil)
	wantStatus(t, r, http.StatusOK)
	var me struct{ Email, Role string }
	r.decode(t, &me)
	if me.Email != "carol@example.com" || me.Role != "USER" {
		t.Fatalf("me = %+v", me)
	}
}

func TestOAuthErrorsGoBackToTheApp(t *testing.T) {
	e := newEnv(t)
	tests := map[string]struct {
		query url.Values
		code  string
	}{
		"consent denied":   {url.Values{"error": {"access_denied"}}, "OAUTH_LOGIN_FAILED"},
		"exchange failed":  {url.Values{"code": {"denied"}}, "OAUTH_LOGIN_FAILED"},
		"unverified email": {url.Values{"code": {"unverified"}}, "EMAIL_NOT_VERIFIED"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			state, cookie := startLogin(t, e, appCallback)
			tt.query.Set("state", state)
			v := fragment(t, callback(t, e, cookie, tt.query))
			if v.Get("error") != tt.code || v.Get("access_token") != "" {
				t.Fatalf("fragment = %v, want error %s", v, tt.code)
			}
		})
	}
}

func TestOAuthRejectsForgedOrUnsafeRequests(t *testing.T) {
	e := newEnv(t)

	// A redirect_uri that is not on the allow-list is refused up front.
	resp, err := noRedirects().Get(e.srv.URL + httpapi.Prefix + "/auth/oauth/google/authorize?redirect_uri=" +
		url.QueryEscape("https://evil.test/steal"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unlisted redirect: status %d, want 400", resp.StatusCode)
	}

	// Without the login cookie, or with a state that does not match it, the
	// callback answers itself and never redirects anywhere.
	state, cookie := startLogin(t, e, appCallback)
	if r := callback(t, e, nil, url.Values{"state": {state}, "code": {"x"}}); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("no cookie: status %d, want 401", r.StatusCode)
	}
	if r := callback(t, e, cookie, url.Values{"state": {"forged"}, "code": {"x"}}); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("forged state: status %d, want 401", r.StatusCode)
	}
	if r := callback(t, e, &http.Cookie{Name: "oauth_login", Value: "tampered"}, url.Values{"state": {state}, "code": {"x"}}); r.StatusCode != http.StatusUnauthorized {
		t.Errorf("tampered cookie: status %d, want 401", r.StatusCode)
	}
}
