// Package authserver is a small OAuth 2.1 authorization server. It signs users
// in through YNAB and gives MCP clients tokens of its own, so that YNAB's
// tokens never leave this server.
package authserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aaronellington/ynab-go/mcp/internal/store"
	"github.com/aaronellington/ynab-go/mcp/internal/ynabauth"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

const (
	ScopeRead  = "ynab:read"
	ScopeWrite = "ynab:write"

	// GrantIDKey is the auth.TokenInfo.Extra key that holds the grant ID.
	GrantIDKey = "grant_id"
	// YNABTokenKey is the auth.TokenInfo.Extra key that holds YNAB's token.
	YNABTokenKey = "ynab_token"

	ResourcePath         = "/mcp"
	ResourceMetadataPath = "/.well-known/oauth-protected-resource"

	flowConsent    = "consent"
	flowSignIn     = "sign-in"
	flowDisconnect = "disconnect"

	maxFormBytes = 64 << 10
	// YNAB's tokens last two hours. Renew early so none expires mid-request.
	renewBefore = 5 * time.Minute
)

var challengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

type Config struct {
	// PublicURL is the origin users and clients reach this server at.
	PublicURL string
	// AllowedUserIDs limits who can sign in. Empty means everybody.
	AllowedUserIDs []string
	// Contact is shown on the privacy page.
	Contact string
	Store   *store.Store
	YNAB    *ynabauth.Client
	// UserID asks YNAB who an access token belongs to.
	UserID func(ctx context.Context, accessToken string) (string, error)
	Log    *slog.Logger
	// MetadataHTTPClient fetches client metadata. Leave nil outside of tests.
	MetadataHTTPClient *http.Client
}

type Server struct {
	config  Config
	log     *slog.Logger
	store   *store.Store
	clients *clientDirectory
	secure  bool

	renewals sync.Map // grant ID to *sync.Mutex
}

func New(config Config) *Server {
	if config.MetadataHTTPClient == nil {
		config.MetadataHTTPClient = newMetadataHTTPClient()
	}

	return &Server{
		config: config,
		log:    config.Log,
		store:  config.Store,
		clients: &clientDirectory{
			store:      config.Store,
			httpClient: config.MetadataHTTPClient,
			cache:      map[string]cachedClient{},
		},
		secure: strings.HasPrefix(config.PublicURL, "https://"),
	}
}

func (s *Server) resource() string { return s.config.PublicURL + ResourcePath }

// Routes adds all pages and OAuth endpoints to mux.
func (s *Server) Routes(mux *http.ServeMux) {
	forms := http.NewCrossOriginProtection()

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		s.render(w, http.StatusOK, homePage, "MCP for YNAB", s.resource())
	})
	mux.HandleFunc("GET /privacy", func(w http.ResponseWriter, _ *http.Request) {
		s.render(w, http.StatusOK, privacyPage, "Privacy policy", s.config.Contact)
	})
	mux.HandleFunc("GET /disconnect", s.showDisconnect)
	mux.Handle("POST /disconnect", forms.Handler(http.HandlerFunc(s.disconnect)))

	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.Handle("POST /oauth/authorize", forms.Handler(http.HandlerFunc(s.decide)))
	mux.HandleFunc("GET /oauth/callback", s.callback)

	for path, handler := range map[string]http.HandlerFunc{
		"POST /oauth/token":                           s.token,
		"POST /oauth/register":                        s.register,
		"POST /oauth/revoke":                          s.revoke,
		"GET " + ResourceMetadataPath:                 s.resourceMetadata,
		"GET " + ResourceMetadataPath + "/mcp":        s.resourceMetadata,
		"GET /.well-known/oauth-authorization-server": s.serverMetadata,
	} {
		mux.Handle(path, CORS(handler))
		_, route, _ := strings.Cut(path, " ")
		mux.Handle("OPTIONS "+route, CORS(handler))
	}
}

// CORS lets browser-based clients in. That is safe on endpoints that take no
// cookies, because a page cannot do more there than any other client.
func CORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Access-Control-Allow-Origin", "*")
		header.Set("Access-Control-Expose-Headers", "WWW-Authenticate")

		if r.Method == http.MethodOptions {
			header.Set("Access-Control-Allow-Methods", "GET, POST, DELETE")
			header.Set("Access-Control-Allow-Headers", "Authorization, *")
			header.Set("Access-Control-Max-Age", "3600")
			w.WriteHeader(http.StatusNoContent)

			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(value); err != nil {
		s.log.Error("write response", "error", err)
	}
}

func (s *Server) oauthError(w http.ResponseWriter, status int, code, description string) {
	s.writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

func (s *Server) internalError(w http.ResponseWriter, action string, err error) {
	s.log.Error(action, "error", err)
	s.oauthError(w, http.StatusInternalServerError, "server_error", "Something went wrong on this server.")
}

func (s *Server) resourceMetadata(w http.ResponseWriter, _ *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 s.resource(),
		"resource_name":            "MCP for YNAB",
		"resource_policy_uri":      s.config.PublicURL + "/privacy",
		"authorization_servers":    []string{s.config.PublicURL},
		"scopes_supported":         []string{ScopeRead, ScopeWrite},
		"bearer_methods_supported": []string{"header"},
	})
}

func (s *Server) serverMetadata(w http.ResponseWriter, _ *http.Request) {
	base := s.config.PublicURL
	s.writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         base,
		"authorization_endpoint":                         base + "/oauth/authorize",
		"token_endpoint":                                 base + "/oauth/token",
		"registration_endpoint":                          base + "/oauth/register",
		"revocation_endpoint":                            base + "/oauth/revoke",
		"scopes_supported":                               []string{ScopeRead, ScopeWrite},
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"code_challenge_methods_supported":               []string{"S256"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	request := struct {
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}{}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxFormBytes)).Decode(&request); err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "The request is not valid JSON.")

		return
	}

	if err := validateRedirectURIs(request.RedirectURIs); err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())

		return
	}

	client := store.Client{
		ID:           store.RandomToken(),
		Name:         cleanName(request.ClientName),
		RedirectURIs: request.RedirectURIs,
	}

	if err := s.store.SaveClient(r.Context(), client); errors.Is(err, store.ErrTooManyClients) {
		s.oauthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "Too many clients are registered.")

		return
	} else if err != nil {
		s.internalError(w, "register client", err)

		return
	}

	s.writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  client.ID,
		"client_id_issued_at":        s.store.Now().Unix(),
		"client_name":                client.Name,
		"redirect_uris":              client.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// request is what the client asked for. It is carried through the sign-in.
type request struct {
	ClientID    string
	RedirectURI string
	State       string
	Challenge   string
	CanWrite    bool
	Verifier    string
}

func (s *Server) cookieName() string {
	if s.secure {
		return "__Host-browser"
	}

	return "browser"
}

func (s *Server) browser(r *http.Request) string {
	cookie, err := r.Cookie(s.cookieName())
	if err != nil {
		return ""
	}

	return cookie.Value
}

// ensureBrowser returns the secret that ties a sign-in to this browser.
func (s *Server) ensureBrowser(w http.ResponseWriter, r *http.Request) string {
	browser := s.browser(r)
	if len(browser) != 43 {
		browser = store.RandomToken()
	}

	http.SetCookie(w, &http.Cookie{
		Name:     s.cookieName(),
		Value:    browser,
		Path:     "/",
		MaxAge:   int((365 * 24 * time.Hour).Seconds()),
		Secure:   s.secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})

	return browser
}

func (s *Server) redirectToClient(w http.ResponseWriter, r *http.Request, to request, values url.Values) {
	target, err := url.Parse(to.RedirectURI)
	if err != nil {
		s.message(w, http.StatusBadRequest, "Cannot continue", "The app gave an invalid return address.")

		return
	}

	query := target.Query()
	for key := range values {
		query.Set(key, values.Get(key))
	}

	if to.State != "" {
		query.Set("state", to.State)
	}

	query.Set("iss", s.config.PublicURL)
	target.RawQuery = query.Encode()

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (s *Server) refuse(w http.ResponseWriter, r *http.Request, to request, code, description string) {
	s.redirectToClient(w, r, to, url.Values{"error": {code}, "error_description": {description}})
}

// authorize shows the consent page. It appears for every sign-in, so that no
// client can benefit from an approval that was given to another one.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	client, err := s.clients.find(r.Context(), query.Get("client_id"))
	if errors.Is(err, errUnknownClient) {
		s.log.Info("unknown client", "error", err)
		s.message(w, http.StatusBadRequest, "Unknown app",
			"This server does not know the app that sent you here. Remove the connection in the app and add it again.")

		return
	} else if err != nil {
		s.log.Error("find client", "error", err)
		s.message(w, http.StatusInternalServerError, "Something went wrong", "Please try again.")

		return
	}

	asked := request{
		ClientID:    client.ID,
		RedirectURI: query.Get("redirect_uri"),
		State:       query.Get("state"),
		Challenge:   query.Get("code_challenge"),
	}

	// Until the redirect URI is verified, errors must stay on this page.
	if !allowsRedirect(client, asked.RedirectURI) {
		s.message(w, http.StatusBadRequest, "Cannot continue",
			"The app asked to send you to an address that it has not registered.")

		return
	}

	switch {
	case query.Get("response_type") != "code":
		s.refuse(w, r, asked, "unsupported_response_type", "Only the code response type is supported.")

		return
	case query.Get("code_challenge_method") != "S256" || !challengePattern.MatchString(asked.Challenge):
		s.refuse(w, r, asked, "invalid_request", "PKCE with S256 is required.")

		return
	case !s.isResource(query["resource"]):
		s.refuse(w, r, asked, "invalid_target", "This server only issues tokens for "+s.resource()+".")

		return
	}

	id, err := s.store.SaveFlow(r.Context(), flowConsent, s.ensureBrowser(w, r), asked)
	if err != nil {
		s.log.Error("save request", "error", err)
		s.message(w, http.StatusInternalServerError, "Something went wrong", "Please try again.")

		return
	}

	data := consentData{Client: client, RedirectURI: asked.RedirectURI, Request: id}
	if strings.HasPrefix(client.ID, "https://") {
		data.ClientURL = client.ID
	}

	s.render(w, http.StatusOK, consentPage, "Connect to YNAB", data)
}

// isResource accepts a missing resource, which older clients do not send.
func (s *Server) isResource(resources []string) bool {
	return !slices.ContainsFunc(resources, func(resource string) bool {
		resource = strings.TrimSuffix(resource, "/")

		return resource != s.resource() && resource != s.config.PublicURL
	})
}

func (s *Server) expired(w http.ResponseWriter) {
	s.message(w, http.StatusBadRequest, "This sign-in has expired",
		"Go back to the app and connect again. Cookies must be enabled.")
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)

	asked := request{}
	browser := s.browser(r)

	err := s.store.TakeFlow(r.Context(), flowConsent, browser, r.PostFormValue("request"), &asked)
	if errors.Is(err, store.ErrNotFound) {
		s.expired(w)

		return
	} else if err != nil {
		s.log.Error("load request", "error", err)
		s.message(w, http.StatusInternalServerError, "Something went wrong", "Please try again.")

		return
	}

	if r.PostFormValue("decision") != "approve" {
		s.refuse(w, r, asked, "access_denied", "You cancelled the sign-in.")

		return
	}

	asked.CanWrite = r.PostFormValue("access") == "write"
	s.sendToYNAB(w, r, flowSignIn, browser, asked)
}

func (s *Server) sendToYNAB(w http.ResponseWriter, r *http.Request, kind, browser string, asked request) {
	asked.Verifier = store.RandomToken()

	state, err := s.store.SaveFlow(r.Context(), kind, browser, asked)
	if err != nil {
		s.log.Error("save sign-in", "error", err)
		s.message(w, http.StatusInternalServerError, "Something went wrong", "Please try again.")

		return
	}

	http.Redirect(w, r, s.config.YNAB.AuthorizeURL(state, asked.Verifier, asked.CanWrite), http.StatusFound)
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()
	browser := s.browser(r)
	asked := request{}
	kind := flowSignIn

	err := s.store.TakeFlow(ctx, flowSignIn, browser, query.Get("state"), &asked)
	if errors.Is(err, store.ErrNotFound) {
		kind = flowDisconnect
		err = s.store.TakeFlow(ctx, flowDisconnect, browser, query.Get("state"), &asked)
	}

	if errors.Is(err, store.ErrNotFound) {
		s.expired(w)

		return
	} else if err != nil {
		s.log.Error("load sign-in", "error", err)
		s.message(w, http.StatusInternalServerError, "Something went wrong", "Please try again.")

		return
	}

	fail := func(code, description string) {
		if kind == flowDisconnect {
			s.message(w, http.StatusBadGateway, "Nothing was deleted", description)

			return
		}

		s.refuse(w, r, asked, code, description)
	}

	if query.Get("code") == "" {
		fail("access_denied", "YNAB did not grant access.")

		return
	}

	tokens, err := s.config.YNAB.Exchange(ctx, query.Get("code"), asked.Verifier)
	if err != nil {
		s.log.Error("exchange YNAB code", "error", err)
		fail("server_error", "YNAB did not complete the sign-in. The server's YNAB app may have reached its user limit.")

		return
	}

	userID, err := s.config.UserID(ctx, tokens.Access)
	if err != nil || userID == "" {
		s.log.Error("identify YNAB user", "error", err)
		fail("server_error", "YNAB did not say who signed in.")

		return
	}

	if kind == flowDisconnect {
		if err := s.store.DeleteUser(ctx, userID); err != nil {
			s.log.Error("delete user", "error", err)
			fail("server_error", "Something went wrong. Please try again.")

			return
		}

		s.disconnected(w)

		return
	}

	if len(s.config.AllowedUserIDs) > 0 && !slices.Contains(s.config.AllowedUserIDs, userID) {
		s.log.Warn("user is not on the allowlist", "ynab_user_id", userID)
		fail("access_denied", "This server is private. Ask its operator to allow YNAB user "+userID+".")

		return
	}

	code, err := s.store.CreateGrant(ctx,
		store.Grant{UserID: userID, CanWrite: asked.CanWrite, YNAB: tokens}, browser,
		store.Code{ClientID: asked.ClientID, RedirectURI: asked.RedirectURI, Challenge: asked.Challenge})
	if err != nil {
		s.log.Error("save grant", "error", err)
		fail("server_error", "Something went wrong. Please try again.")

		return
	}

	s.redirectToClient(w, r, asked, url.Values{"code": {code}})
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)

	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/x-www-form-urlencoded" {
		s.oauthError(w, http.StatusBadRequest, "invalid_request", "The request must be form encoded.")

		return
	}

	if err := r.ParseForm(); err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_request", "The request could not be read.")

		return
	}

	form := r.PostForm
	if !s.isResource(form["resource"]) {
		s.oauthError(w, http.StatusBadRequest, "invalid_target", "This server only issues tokens for "+s.resource()+".")

		return
	}

	var (
		issued store.Issued
		err    error
	)

	switch form.Get("grant_type") {
	case "authorization_code":
		issued, err = s.store.ExchangeCode(r.Context(), form.Get("code"), func(code store.Code) bool {
			// OAuth 2.1 dropped redirect_uri here, OAuth 2.0 clients send it.
			return code.ClientID == form.Get("client_id") &&
				(!form.Has("redirect_uri") || form.Get("redirect_uri") == code.RedirectURI) &&
				subtle.ConstantTimeCompare(
					[]byte(ynabauth.Challenge(form.Get("code_verifier"))), []byte(code.Challenge)) == 1
		})
	case "refresh_token":
		issued, err = s.store.Refresh(r.Context(), form.Get("refresh_token"), form.Get("client_id"))
	default:
		s.oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "Use authorization_code or refresh_token.")

		return
	}

	if errors.Is(err, store.ErrNotFound) {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "The code or refresh token is invalid or expired.")

		return
	} else if err != nil {
		s.internalError(w, "issue tokens", err)

		return
	}

	s.writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  issued.Access,
		"token_type":    "Bearer",
		"expires_in":    int(store.AccessLifetime.Seconds()),
		"refresh_token": issued.Refresh,
		"scope":         strings.Join(scopes(issued.CanWrite), " "),
	})
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)

	if err := s.store.RevokeToken(r.Context(), r.PostFormValue("token"), r.PostFormValue("client_id")); err != nil {
		s.internalError(w, "revoke token", err)

		return
	}

	// An unknown token is a success as well, see RFC 7009 section 2.2.
	w.WriteHeader(http.StatusOK)
}

func (s *Server) showDisconnect(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.CountForBrowser(r.Context(), s.browser(r))
	if err != nil {
		s.log.Error("count connections", "error", err)
		s.message(w, http.StatusInternalServerError, "Something went wrong", "Please try again.")

		return
	}

	s.render(w, http.StatusOK, disconnectPage, "Disconnect and delete data", count)
}

func (s *Server) disconnect(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)

	if r.PostFormValue("method") == "ynab" {
		s.sendToYNAB(w, r, flowDisconnect, s.ensureBrowser(w, r), request{})

		return
	}

	if err := s.store.DeleteForBrowser(r.Context(), s.browser(r)); err != nil {
		s.log.Error("disconnect", "error", err)
		s.message(w, http.StatusInternalServerError, "Something went wrong", "Please try again.")

		return
	}

	s.disconnected(w)
}

func (s *Server) disconnected(w http.ResponseWriter) {
	s.message(w, http.StatusOK, "Disconnected", "Your sign-ins and YNAB tokens were deleted from this server.")
}

func scopes(canWrite bool) []string {
	if canWrite {
		return []string{ScopeRead, ScopeWrite}
	}

	return []string{ScopeRead}
}

// VerifyToken is an auth.TokenVerifier. It also renews the YNAB token, so that
// a client whose YNAB sign-in has ended is told to sign in again.
func (s *Server) VerifyToken(ctx context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	grant, expiresAt, err := s.store.GrantByAccessToken(ctx, token)
	if err == nil {
		grant, err = s.renew(ctx, grant)
	}

	if errors.Is(err, store.ErrNotFound) {
		return nil, auth.ErrInvalidToken
	} else if err != nil {
		s.log.Error("verify token", "error", err)

		return nil, errors.New("the sign-in could not be checked, try again later")
	}

	// Removing somebody from the allowlist also ends their existing access.
	if len(s.config.AllowedUserIDs) > 0 && !slices.Contains(s.config.AllowedUserIDs, grant.UserID) {
		return nil, auth.ErrInvalidToken
	}

	return &auth.TokenInfo{
		Scopes:     scopes(grant.CanWrite),
		Expiration: expiresAt,
		UserID:     grant.UserID,
		Extra:      map[string]any{GrantIDKey: grant.ID, YNABTokenKey: grant.YNAB.Access},
	}, nil
}

func (s *Server) renew(ctx context.Context, grant store.Grant) (store.Grant, error) {
	if time.Until(grant.YNAB.ExpiresAt) > renewBefore {
		return grant, nil
	}

	// A refresh token may only work once, so requests must take turns, and a
	// client that hangs up must not make us lose YNAB's answer.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	lock, _ := s.renewals.LoadOrStore(grant.ID, &sync.Mutex{})

	mutex, _ := lock.(*sync.Mutex)
	mutex.Lock()
	defer mutex.Unlock()

	grant, err := s.store.Grant(ctx, grant.ID)
	if err != nil || time.Until(grant.YNAB.ExpiresAt) > renewBefore {
		return grant, err
	}

	tokens, err := s.config.YNAB.Refresh(ctx, grant.YNAB.Refresh)
	if errors.Is(err, ynabauth.ErrInvalidGrant) {
		s.log.Info("YNAB sign-in has ended")

		if err := s.EndGrant(ctx, grant.ID); err != nil {
			return grant, err
		}

		return grant, store.ErrNotFound
	} else if err != nil {
		return grant, err
	}

	grant.YNAB = tokens

	return grant, s.store.UpdateYNABTokens(ctx, grant.ID, tokens)
}

// EndGrant makes the client sign in again.
func (s *Server) EndGrant(ctx context.Context, grantID string) error {
	s.renewals.Delete(grantID)

	return s.store.DeleteGrant(ctx, grantID)
}
