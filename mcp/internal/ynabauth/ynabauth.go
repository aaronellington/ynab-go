// Package ynabauth is a client for YNAB's OAuth endpoints.
package ynabauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aaronellington/ynab-go/mcp/internal/store"
)

const (
	authorizeURL = "https://app.ynab.com/oauth/authorize"
	tokenURL     = "https://app.ynab.com/oauth/token" //nolint:gosec // not a credential
)

// ErrInvalidGrant means YNAB no longer accepts the code or refresh token.
var ErrInvalidGrant = errors.New("YNAB rejected the sign-in")

type Client struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
	HTTPClient   *http.Client
}

// Challenge returns the PKCE S256 challenge for a verifier.
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthorizeURL is where the user signs in to YNAB.
func (c *Client) AuthorizeURL(state, verifier string, canWrite bool) string {
	query := url.Values{
		"client_id":             {c.ClientID},
		"redirect_uri":          {c.RedirectURI},
		"response_type":         {"code"},
		"state":                 {state},
		"code_challenge":        {Challenge(verifier)},
		"code_challenge_method": {"S256"},
	}
	if !canWrite {
		query.Set("scope", "read-only")
	}

	return authorizeURL + "?" + query.Encode()
}

func (c *Client) Exchange(ctx context.Context, code, verifier string) (store.YNABTokens, error) {
	return c.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {c.RedirectURI},
		"code":          {code},
		"code_verifier": {verifier},
	})
}

func (c *Client) Refresh(ctx context.Context, refreshToken string) (store.YNABTokens, error) {
	tokens, err := c.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	})
	if err == nil && tokens.Refresh == "" {
		tokens.Refresh = refreshToken
	}

	return tokens, err
}

func (c *Client) token(ctx context.Context, form url.Values) (store.YNABTokens, error) {
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return store.YNABTokens{}, err
	}

	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")

	response, err := c.HTTPClient.Do(request)
	if err != nil {
		return store.YNABTokens{}, fmt.Errorf("reach YNAB: %w", err)
	}

	defer func() {
		_ = response.Body.Close()
	}()

	body := struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
	}{}
	decodeErr := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body)

	if response.StatusCode != http.StatusOK {
		if body.Error == "invalid_grant" {
			return store.YNABTokens{}, ErrInvalidGrant
		}

		return store.YNABTokens{}, fmt.Errorf("YNAB token request failed with status %d %q", response.StatusCode, body.Error)
	}

	if decodeErr != nil {
		return store.YNABTokens{}, fmt.Errorf("read YNAB token response: %w", decodeErr)
	}

	if body.AccessToken == "" {
		return store.YNABTokens{}, errors.New("YNAB token response has no access token")
	}

	return store.YNABTokens{
		Access:    body.AccessToken,
		Refresh:   body.RefreshToken,
		ExpiresAt: time.Now().Add(time.Duration(body.ExpiresIn) * time.Second),
	}, nil
}
