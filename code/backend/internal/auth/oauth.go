package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Profile is what a provider tells us about the person signing in.
type Profile struct {
	Provider      string
	Subject       string // the provider's stable user id
	Email         string
	EmailVerified bool
	Name          string
}

// Provider is an OAuth 2.0 provider using the authorization code flow with PKCE.
type Provider interface {
	Name() string
	// AuthCodeURL is the provider's consent page to redirect the browser to.
	AuthCodeURL(state, codeChallenge, redirectURI string) string
	// Exchange trades the code for an access token and reads the profile.
	Exchange(ctx context.Context, code, codeVerifier, redirectURI string) (Profile, error)
}

// ClientConfig holds the credentials registered with a provider.
type ClientConfig struct {
	ClientID     string
	ClientSecret string
}

// NewPKCE returns a code verifier and its S256 challenge (RFC 7636).
func NewPKCE() (verifier, challenge string) {
	verifier = rand.Text() + rand.Text() // 52 base32 characters, 260 bits
	sum := sha256.Sum256([]byte(verifier))
	return verifier, b64url.EncodeToString(sum[:])
}

const maxResponseBytes = 1 << 20

// oauthProvider holds what every provider has in common. Each provider only
// adds its URLs, scopes and a way to read the profile.
type oauthProvider struct {
	name     string
	authURL  string
	tokenURL string
	scopes   []string
	cfg      ClientConfig
	client   *http.Client
	profile  func(ctx context.Context, p *oauthProvider, accessToken string) (Profile, error)
}

func (p *oauthProvider) Name() string { return p.name }

func (p *oauthProvider) AuthCodeURL(state, codeChallenge, redirectURI string) string {
	v := url.Values{
		"response_type":         {"code"},
		"client_id":             {p.cfg.ClientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {strings.Join(p.scopes, " ")},
		"state":                 {state},
		"code_challenge":        {codeChallenge},
		"code_challenge_method": {"S256"},
	}
	return p.authURL + "?" + v.Encode()
}

func (p *oauthProvider) Exchange(ctx context.Context, code, codeVerifier, redirectURI string) (Profile, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"client_id":     {p.cfg.ClientID},
		"client_secret": {p.cfg.ClientSecret},
		"code_verifier": {codeVerifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Profile{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err := p.do(req, &tok); err != nil {
		return Profile{}, fmt.Errorf("%s token exchange: %w", p.name, err)
	}
	if tok.Error != "" || tok.AccessToken == "" {
		return Profile{}, fmt.Errorf("%s token exchange: %s %s", p.name, tok.Error, tok.Description)
	}
	prof, err := p.profile(ctx, p, tok.AccessToken)
	if err != nil {
		return Profile{}, fmt.Errorf("%s profile: %w", p.name, err)
	}
	prof.Provider = p.name
	return prof, nil
}

// getJSON calls a provider API with the access token and decodes the reply.
func (p *oauthProvider) getJSON(ctx context.Context, rawURL, accessToken string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	return p.do(req, dst)
}

func (p *oauthProvider) do(req *http.Request, dst any) error {
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, maxResponseBytes)
	if resp.StatusCode/100 != 2 {
		// Providers explain refusals in a "message" (GitHub) or
		// "error_description" (OAuth) field; keep it for the log.
		var e struct {
			Message     string `json:"message"`
			Description string `json:"error_description"`
		}
		_ = json.NewDecoder(io.LimitReader(body, 4096)).Decode(&e)
		detail := cmp.Or(e.Message, e.Description)
		if len(detail) > 200 {
			detail = detail[:200]
		}
		return fmt.Errorf("%s %s%s: unexpected status %s: %q", req.Method, req.URL.Host, req.URL.Path, resp.Status, detail)
	}
	return json.NewDecoder(body).Decode(dst)
}

// NewGoogle returns the Google provider (OpenID Connect userinfo).
func NewGoogle(cfg ClientConfig, client *http.Client) Provider {
	return &oauthProvider{
		name:     "google",
		authURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		tokenURL: "https://oauth2.googleapis.com/token",
		scopes:   []string{"openid", "email", "profile"},
		cfg:      cfg,
		client:   client,
		profile: func(ctx context.Context, p *oauthProvider, token string) (Profile, error) {
			var info struct {
				Sub           string `json:"sub"`
				Email         string `json:"email"`
				EmailVerified bool   `json:"email_verified"`
				Name          string `json:"name"`
			}
			if err := p.getJSON(ctx, "https://openidconnect.googleapis.com/v1/userinfo", token, &info); err != nil {
				return Profile{}, err
			}
			if info.Sub == "" {
				return Profile{}, errors.New("missing subject")
			}
			return Profile{Subject: info.Sub, Email: info.Email, EmailVerified: info.EmailVerified, Name: info.Name}, nil
		},
	}
}

// NewGitHub returns the GitHub provider. GitHub's /user does not say whether
// the email is verified, so the email comes from /user/emails: the primary
// address, only if it is verified.
func NewGitHub(cfg ClientConfig, client *http.Client) Provider {
	return &oauthProvider{
		name:     "github",
		authURL:  "https://github.com/login/oauth/authorize",
		tokenURL: "https://github.com/login/oauth/access_token",
		scopes:   []string{"read:user", "user:email"},
		cfg:      cfg,
		client:   client,
		profile: func(ctx context.Context, p *oauthProvider, token string) (Profile, error) {
			var u struct {
				ID    int64  `json:"id"`
				Login string `json:"login"`
				Name  string `json:"name"`
			}
			if err := p.getJSON(ctx, "https://api.github.com/user", token, &u); err != nil {
				return Profile{}, err
			}
			if u.ID == 0 {
				return Profile{}, errors.New("missing user id")
			}
			var emails []struct {
				Email    string `json:"email"`
				Primary  bool   `json:"primary"`
				Verified bool   `json:"verified"`
			}
			if err := p.getJSON(ctx, "https://api.github.com/user/emails", token, &emails); err != nil {
				return Profile{}, err
			}
			prof := Profile{Subject: strconv.FormatInt(u.ID, 10), Name: u.Name}
			if prof.Name == "" {
				prof.Name = u.Login
			}
			for _, e := range emails {
				if e.Primary {
					prof.Email, prof.EmailVerified = e.Email, e.Verified
				}
			}
			return prof, nil
		},
	}
}
