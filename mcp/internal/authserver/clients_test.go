package authserver

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestIsPublicAddress(t *testing.T) {
	for address, expected := range map[string]bool{
		"1.1.1.1":                true,
		"2606:4700:4700::1111":   true,
		"127.0.0.1":              false,
		"10.1.2.3":               false,
		"172.17.0.1":             false,
		"192.168.1.1":            false,
		"169.254.169.254":        false,
		"100.64.0.1":             false,
		"0.0.0.0":                false,
		"255.255.255.255":        false,
		"::1":                    false,
		"::ffff:127.0.0.1":       false,
		"fd00::1":                false,
		"fe80::1":                false,
		"64:ff9b::7f00:1":        false,
		"2002:7f00:1::":          false,
		"2001:0:4136:e378::7f00": false,
	} {
		if actual := isPublicAddress(netip.MustParseAddr(address)); actual != expected {
			t.Errorf("%s: got %t", address, actual)
		}
	}
}

func TestMetadataClientRefusesLocalAddresses(t *testing.T) {
	response, err := newMetadataHTTPClient().Get("https://localhost/client.json")
	if err == nil {
		_ = response.Body.Close()
	}

	if err == nil || !strings.Contains(err.Error(), "address is not public") {
		t.Fatalf("got %v", err)
	}
}

func TestValidateRedirectURIs(t *testing.T) {
	for uri, valid := range map[string]bool{
		"https://example.com/callback":     true,
		"http://localhost:1234/callback":   true,
		"http://127.0.0.1/callback":        true,
		"cursor://anysphere.cursor/oauth":  true,
		"http://example.com/callback":      false,
		"http://localhost.example.com/":    false,
		"https://user:pass@example.com/":   false,
		"https://example.com/callback#top": false,
		"javascript:alert(1)":              false,
		"JavaScript:alert(1)":              false,
		"data:text/html,x":                 false,
		"/callback":                        false,
		"":                                 false,
	} {
		if err := validateRedirectURIs([]string{uri}); (err == nil) != valid {
			t.Errorf("%q: %v", uri, err)
		}
	}

	if validateRedirectURIs(nil) == nil {
		t.Error("an empty list was accepted")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientMetadataDocument(t *testing.T) {
	const id = "https://app.example/client.json"

	valid := `{"client_id":"` + id + `","client_name":"App","redirect_uris":["http://localhost/callback"]}`

	for name, test := range map[string]struct {
		id     string
		status int
		body   string
		valid  bool
	}{
		"valid":        {id, 200, valid, true},
		"other ID":     {"https://evil.example/client.json", 200, valid, false},
		"no path":      {"https://app.example", 200, valid, false},
		"dot segments": {"https://app.example/a/../client.json", 200, valid, false},
		"odd port":     {"https://app.example:8443/client.json", 200, valid, false},
		"redirect":     {id, 302, valid, false},
		"no redirects": {id, 200, `{"client_id":"` + id + `"}`, false},
		"too large":    {id, 200, valid + strings.Repeat(" ", maxMetadataBytes), false},
		"not JSON":     {id, 200, "<html>", false},
	} {
		t.Run(name, func(t *testing.T) {
			fetches := 0
			directory := clientDirectory{
				cache: map[string]cachedClient{},
				httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
					fetches++

					return &http.Response{
						StatusCode: test.status, Header: http.Header{},
						Body: io.NopCloser(strings.NewReader(test.body)),
					}, nil
				})},
			}

			for range 2 {
				client, err := directory.find(context.Background(), test.id)
				if (err == nil) != test.valid {
					t.Fatalf("%+v %v", client, err)
				}
			}

			if test.valid && fetches != 1 {
				t.Fatalf("fetched %d times", fetches)
			}
		})
	}
}
