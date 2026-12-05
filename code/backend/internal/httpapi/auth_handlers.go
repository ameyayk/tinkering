package httpapi

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"todoapp/internal/apperr"
	"todoapp/internal/auth"
	"todoapp/internal/user"
)

const (
	stateCookie   = "oauth_login"
	loginStateTTL = 10 * time.Minute
)

var errLoginFailed = apperr.New(apperr.KindUnauthorized, "OAUTH_LOGIN_FAILED", "the sign-in could not be completed; please start again")

func (s *server) adminLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserName string `json:"userName"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body, false); err != nil {
		s.writeError(w, r, err)
		return
	}
	if body.UserName == "" || body.Password == "" {
		s.writeError(w, r, apperr.Invalid("body", "userName and password are required"))
		return
	}
	u, err := s.Users.AdminLogin(r.Context(), body.UserName, body.Password)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	s.issueToken(w, r, u)
}

func (s *server) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	p, ok := s.Providers[r.PathValue("provider")]
	if !ok {
		s.writeError(w, r, apperr.ErrNotFound)
		return
	}
	// Exact match against an allow-list, so the sign-in cannot be used as an
	// open redirect.
	redirect := r.URL.Query().Get("redirect_uri")
	if redirect != "" && !slices.Contains(s.AllowedRedirects, redirect) {
		s.writeError(w, r, apperr.Invalid("redirect_uri", "not an allowed redirect"))
		return
	}
	verifier, challenge := auth.NewPKCE()
	ls := auth.LoginState{
		Provider:  p.Name(),
		State:     rand.Text(),
		Verifier:  verifier,
		Redirect:  redirect,
		ExpiresAt: time.Now().Add(loginStateTTL).Unix(),
	}
	sealed, err := s.States.Seal(ls)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     stateCookie,
		Value:    sealed,
		Path:     Prefix + "/auth/oauth/",
		MaxAge:   int(loginStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   strings.HasPrefix(s.PublicBaseURL, "https://"),
		SameSite: http.SameSiteLaxMode, // the provider's redirect back is a top-level GET
	})
	http.Redirect(w, r, p.AuthCodeURL(ls.State, challenge, s.callbackURL(p.Name())), http.StatusFound)
}

func (s *server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	p, ok := s.Providers[r.PathValue("provider")]
	if !ok {
		s.writeError(w, r, apperr.ErrNotFound)
		return
	}
	// The login state is single-use: clear the cookie whatever happens next.
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Path: Prefix + "/auth/oauth/", MaxAge: -1, HttpOnly: true})

	q := r.URL.Query()
	c, err := r.Cookie(stateCookie)
	if err != nil {
		s.writeError(w, r, errLoginFailed)
		return
	}
	ls, err := s.States.Open(c.Value)
	if err != nil || ls.Provider != p.Name() ||
		subtle.ConstantTimeCompare([]byte(ls.State), []byte(q.Get("state"))) != 1 {
		s.writeError(w, r, errLoginFailed)
		return
	}
	// From here the state is trusted, and so is ls.Redirect: it was checked
	// against the allow-list when the sign-in started.
	fail := func(err error) {
		if ls.Redirect == "" {
			s.writeError(w, r, err)
			return
		}
		code := errLoginFailed.Code
		var ae *apperr.Error
		if errors.As(err, &ae) {
			code = ae.Code
		}
		redirectWithFragment(w, r, ls.Redirect, url.Values{"error": {code}})
	}
	code := q.Get("code")
	if q.Get("error") != "" || code == "" { // e.g. the user denied consent
		fail(errLoginFailed)
		return
	}
	prof, err := p.Exchange(r.Context(), code, ls.Verifier, s.callbackURL(p.Name()))
	if err != nil {
		s.Logger.WarnContext(r.Context(), "oauth exchange failed", "provider", p.Name(), "err", err)
		fail(errLoginFailed)
		return
	}
	u, err := s.Users.ResolveOAuth(r.Context(), user.OAuthProfile{
		Provider:      prof.Provider,
		Subject:       prof.Subject,
		Email:         prof.Email,
		Name:          prof.Name,
		EmailVerified: prof.EmailVerified,
	})
	if err != nil {
		fail(err)
		return
	}
	if ls.Redirect == "" {
		s.issueToken(w, r, u)
		return
	}
	// Browser sign-in: hand the token to the frontend in the URL fragment.
	// Browsers never send the fragment to a server, so the token stays out
	// of server and proxy logs. The frontend removes it from the address bar
	// straight away.
	token, claims, err := s.Tokens.Issue(u.ID, string(u.Role))
	if err != nil {
		fail(err)
		return
	}
	redirectWithFragment(w, r, ls.Redirect, url.Values{
		"access_token": {token},
		"token_id":     {claims.ID},
		"token_type":   {"Bearer"},
		"expires_in":   {strconv.Itoa(int(s.Tokens.TTL().Seconds()))},
	})
}

func redirectWithFragment(w http.ResponseWriter, r *http.Request, target string, v url.Values) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, target+"#"+v.Encode(), http.StatusFound)
}

func (s *server) callbackURL(provider string) string {
	return strings.TrimSuffix(s.PublicBaseURL, "/") + Prefix + "/auth/oauth/" + provider + "/callback"
}

func (s *server) issueToken(w http.ResponseWriter, r *http.Request, u user.User) {
	token, claims, err := s.Tokens.Issue(u.ID, string(u.Role))
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, authTokenJSON{
		AccessToken: token,
		TokenID:     claims.ID,
		TokenType:   "Bearer",
		ExpiresIn:   int(s.Tokens.TTL().Seconds()),
		User:        toUserJSON(u),
	})
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	u, err := s.Users.Get(r.Context(), actorFrom(r.Context()).ID)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toUserJSON(u))
}
