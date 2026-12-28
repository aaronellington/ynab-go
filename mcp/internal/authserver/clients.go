package authserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aaronellington/ynab-go/mcp/internal/store"
)

const (
	maxMetadataBytes  = 64 << 10
	metadataLifetime  = 10 * time.Minute
	maxCachedMetadata = 256
	maxRedirectURIs   = 20
	maxURILength      = 2048
	maxNameLength     = 100
)

// blockedPrefixes are ranges that netip considers global but that do not lead
// to the public internet, or that can embed a private IPv4 address.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

var publicIPv6 = netip.MustParsePrefix("2000::/3")

func isPublicAddress(address netip.Addr) bool {
	address = address.Unmap()

	if !address.IsGlobalUnicast() || address.IsPrivate() || address.Zone() != "" {
		return false
	}

	if address.Is6() && !publicIPv6.Contains(address) {
		return false
	}

	return !slices.ContainsFunc(blockedPrefixes, func(prefix netip.Prefix) bool {
		return prefix.Contains(address)
	})
}

// newMetadataHTTPClient returns a client for fetching documents from URLs that
// strangers choose. It checks the address after DNS resolution, right before
// connecting, so that a hostname cannot point it at the local network.
func newMetadataHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			target, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}

			if !isPublicAddress(target.Addr()) {
				return errors.New("address is not public")
			}

			return nil
		},
	}

	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext:            dialer.DialContext,
			TLSHandshakeTimeout:    5 * time.Second,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: maxMetadataBytes,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type cachedClient struct {
	client    store.Client
	expiresAt time.Time
}

// clientDirectory finds clients by ID: either registered with this server, or
// described by a document that the ID itself links to.
type clientDirectory struct {
	store      *store.Store
	httpClient *http.Client

	mutex sync.Mutex
	cache map[string]cachedClient
}

var errUnknownClient = errors.New("unknown client")

func (d *clientDirectory) find(ctx context.Context, id string) (store.Client, error) {
	if !strings.HasPrefix(id, "https://") {
		client, err := d.store.Client(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return store.Client{}, errUnknownClient
		}

		return client, err
	}

	d.mutex.Lock()
	cached, ok := d.cache[id]
	d.mutex.Unlock()

	if ok && time.Now().Before(cached.expiresAt) {
		return cached.client, nil
	}

	client, err := d.fetch(ctx, id)
	if err != nil {
		return store.Client{}, fmt.Errorf("%w: %w", errUnknownClient, err)
	}

	d.mutex.Lock()
	defer d.mutex.Unlock()

	if len(d.cache) >= maxCachedMetadata {
		clear(d.cache)
	}

	d.cache[id] = cachedClient{client: client, expiresAt: time.Now().Add(metadataLifetime)}

	return client, nil
}

func validateMetadataURL(id string) error {
	parsed, err := url.Parse(id)
	if err != nil || len(id) > maxURILength {
		return errors.New("client ID is not a valid URL")
	}

	if parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil ||
		strings.Contains(id, "#") || (parsed.Port() != "" && parsed.Port() != "443") {
		return errors.New("client ID must be a plain https URL")
	}

	if parsed.Path == "" || parsed.Path == "/" {
		return errors.New("client ID URL must have a path")
	}

	for segment := range strings.SplitSeq(parsed.Path, "/") {
		if segment == "." || segment == ".." {
			return errors.New("client ID URL must not have dot segments")
		}
	}

	return nil
}

func (d *clientDirectory) fetch(ctx context.Context, id string) (store.Client, error) {
	if err := validateMetadataURL(id); err != nil {
		return store.Client{}, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, id, http.NoBody)
	if err != nil {
		return store.Client{}, err
	}

	request.Header.Set("Accept", "application/json")

	response, err := d.httpClient.Do(request)
	if err != nil {
		return store.Client{}, errors.New("client metadata could not be fetched")
	}

	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode != http.StatusOK {
		return store.Client{}, errors.New("client metadata could not be fetched")
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxMetadataBytes+1))
	if err != nil || len(body) > maxMetadataBytes {
		return store.Client{}, errors.New("client metadata could not be read")
	}

	document := struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
	}{}
	if err := json.Unmarshal(body, &document); err != nil {
		return store.Client{}, errors.New("client metadata is not valid JSON")
	}

	if document.ClientID != id {
		return store.Client{}, errors.New("client metadata is for a different client ID")
	}

	if err := validateRedirectURIs(document.RedirectURIs); err != nil {
		return store.Client{}, err
	}

	return store.Client{
		ID:           id,
		Name:         cleanName(document.ClientName),
		RedirectURIs: document.RedirectURIs,
	}, nil
}

func cleanName(name string) string {
	name = strings.Join(strings.Fields(strings.ToValidUTF8(name, "")), " ")
	if name == "" {
		return "Unnamed client"
	}

	if runes := []rune(name); len(runes) > maxNameLength {
		return string(runes[:maxNameLength]) + "…"
	}

	return name
}

func isLoopback(uri *url.URL) bool {
	host := uri.Hostname()

	return uri.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

func validateRedirectURIs(uris []string) error {
	if len(uris) == 0 || len(uris) > maxRedirectURIs {
		return fmt.Errorf("between 1 and %d redirect_uris are required", maxRedirectURIs)
	}

	for _, uri := range uris {
		parsed, err := url.Parse(uri)
		if err != nil || len(uri) > maxURILength || parsed.User != nil || strings.Contains(uri, "#") {
			return errors.New("redirect_uris contains an invalid URI")
		}

		switch strings.ToLower(parsed.Scheme) {
		case "https":
			if parsed.Hostname() == "" {
				return errors.New("redirect_uris contains an invalid URI")
			}
		case "http":
			if !isLoopback(parsed) {
				return errors.New("http redirect_uris are only allowed for localhost")
			}
		case "", "about", "blob", "data", "file", "filesystem", "ftp", "javascript", "vbscript", "view-source", "ws", "wss":
			return errors.New("redirect_uris contains a scheme that is not allowed")
		}
	}

	return nil
}

// allowsRedirect requires an exact match. The one exception is the port of a
// loopback address, which native apps pick at runtime (RFC 8252 section 7.3).
func allowsRedirect(client store.Client, requested string) bool {
	if slices.Contains(client.RedirectURIs, requested) {
		return true
	}

	parsed, err := url.Parse(requested)
	if err != nil || !isLoopback(parsed) || parsed.User != nil || strings.Contains(requested, "#") {
		return false
	}

	return slices.ContainsFunc(client.RedirectURIs, func(registered string) bool {
		candidate, err := url.Parse(registered)

		return err == nil && isLoopback(candidate) &&
			candidate.Hostname() == parsed.Hostname() &&
			candidate.EscapedPath() == parsed.EscapedPath() &&
			candidate.RawQuery == parsed.RawQuery
	})
}
