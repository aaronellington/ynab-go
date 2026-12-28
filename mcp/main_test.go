package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aaronellington/ynab-go/mcp/internal/store"
	"github.com/aaronellington/ynab-go/mcp/internal/ynabauth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	userID    = "aaaaaaaa-0000-0000-0000-000000000001"
	accountID = "bbbbbbbb-0000-0000-0000-000000000001"
	groceries = "cccccccc-0000-0000-0000-000000000001"
	redirect  = "http://localhost:9999/callback"
)

// fakeYNAB plays both YNAB's API and its OAuth server.
type fakeYNAB struct {
	mutex        sync.Mutex
	calls        []string
	bodies       []string
	challenge    string
	issued       int
	refreshes    int
	expiresIn    int
	refreshError string
	apiStatus    int
	month        string
}

func (f *fakeYNAB) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	body := []byte{}
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}

	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	f.bodies = append(f.bodies, string(body))

	respond := func(status int, value string) (*http.Response, error) {
		return &http.Response{
			StatusCode: status, Header: http.Header{}, Request: r,
			Body: io.NopCloser(strings.NewReader(value)),
		}, nil
	}

	if r.URL.Host == "app.ynab.com" {
		form, _ := url.ParseQuery(string(body))
		if form.Get("client_secret") != "ynab-secret" {
			return respond(401, `{"error":"invalid_client"}`)
		}

		if form.Get("grant_type") == "refresh_token" {
			f.refreshes++

			if f.refreshError != "" {
				return respond(400, `{"error":"`+f.refreshError+`"}`)
			}
		} else if ynabauth.Challenge(form.Get("code_verifier")) != f.challenge {
			return respond(400, `{"error":"invalid_grant"}`)
		}

		f.issued++

		return respond(200, fmt.Sprintf(
			`{"access_token":"ynab-access-%d","refresh_token":"ynab-refresh-%d","expires_in":%d}`,
			f.issued, f.issued, f.expiresIn))
	}

	if want := fmt.Sprintf("Bearer ynab-access-%d", f.issued); r.Header.Get("Authorization") != want {
		return respond(401, `{"error":{"id":"401","name":"unauthorized","detail":"Unauthorized"}}`)
	}

	if f.apiStatus != 0 {
		return respond(f.apiStatus, fmt.Sprintf(`{"error":{"id":"%d","name":"x","detail":"detail"}}`, f.apiStatus))
	}

	account := `{"id":"` + accountID + `","name":"Checking","type":"checking","on_budget":true,"balance":-12340}`

	switch r.Method + " " + r.URL.Path {
	case "GET /v1/user":
		return respond(200, `{"data":{"user":{"id":"`+userID+`"}}}`)
	case "GET /v1/budgets/last-used/accounts":
		return respond(200, `{"data":{"accounts":[`+account+
			`,{"id":"closed","name":"Old","closed":true},{"id":"tracking","name":"House","on_budget":false}]}}`)
	case "POST /v1/budgets/last-used/accounts":
		return respond(201, `{"data":{"account":`+account+`}}`)
	case "GET /v1/budgets/last-used":
		return respond(200, `{"data":{"budget":{"name":"Home","first_month":"2020-01-01","last_month":"2030-01-01",
			"category_groups":[{"id":"g1","name":"Everyday"}],
			"months":[{"month":"`+f.month+`-01","to_be_budgeted":5000,"categories":[
				{"id":"`+groceries+`","category_group_id":"g1","name":"Groceries","balance":-1500},
				{"id":"gone","name":"Gone","deleted":true},
				{"id":"hidden","name":"Hidden","hidden":true}]}]}}}`)
	case "GET /v1/budgets/last-used/transactions":
		return respond(200, `{"data":{"transactions":[
			{"id":"t1","date":"2026-01-01","amount":-1000,"account_id":"`+accountID+`","payee_name":"Corner Shop","category_id":"`+groceries+`"},
			{"id":"t2","date":"2026-01-03","amount":-2000,"account_id":"`+accountID+`","payee_name":"Mystery"},
			{"id":"t3","date":"2026-01-02","amount":-3000,"account_id":"`+accountID+`","payee_name":"Split","subtransactions":[
				{"id":"s1","amount":-3000,"category_id":"`+groceries+`"}]},
			{"id":"t4","date":"2026-01-04","amount":9000,"account_id":"tracking"},
			{"id":"t5","date":"2026-01-05","amount":9000,"account_id":"`+accountID+`","deleted":true}]}}`)
	}

	return respond(404, `{"error":{"id":"404.2","name":"resource_not_found","detail":"Resource not found"}}`)
}

func (f *fakeYNAB) set(change func()) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	change()
}

type fixture struct {
	t        *testing.T
	ynab     *fakeYNAB
	server   *httptest.Server
	store    *store.Store
	browser  *http.Client
	clientID string
}

func setUp(t *testing.T, allowed ...string) *fixture {
	t.Helper()

	database, err := store.Open(filepath.Join(t.TempDir(), "test.db"), bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}

	f := &fixture{t: t, store: database, ynab: &fakeYNAB{expiresIn: 7200, month: time.Now().Format("2006-01")}}
	f.server = httptest.NewUnstartedServer(nil)
	f.server.Config.Handler = newHandler(config{
		PublicURL: "http://" + f.server.Listener.Addr().String(), ClientID: "ynab-client",
		ClientSecret: "ynab-secret", AllowedUserIDs: allowed,
	}, database, f.ynab, slog.New(slog.DiscardHandler))
	f.server.Start()
	t.Cleanup(func() {
		f.server.Close()
		_ = database.Close()
	})

	f.browser = newBrowser()
	f.clientID, _ = f.postJSON("/oauth/register", `{"client_name":"<b>Test</b>","redirect_uris":["`+redirect+`"]}`)["client_id"].(string)

	if f.clientID == "" {
		t.Fatal("client was not registered")
	}

	return f
}

func newBrowser() *http.Client {
	jar, _ := cookiejar.New(nil)

	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func (f *fixture) do(client *http.Client, request *http.Request) (*http.Response, string) {
	f.t.Helper()

	response, err := client.Do(request)
	if err != nil {
		f.t.Fatal(err)
	}

	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		f.t.Fatal(err)
	}

	return response, string(body)
}

func (f *fixture) get(client *http.Client, path string) (*http.Response, string) {
	f.t.Helper()

	request, _ := http.NewRequest(http.MethodGet, f.server.URL+path, http.NoBody)

	return f.do(client, request)
}

func (f *fixture) postForm(client *http.Client, path string, form url.Values) (*http.Response, string) {
	f.t.Helper()

	request, _ := http.NewRequest(http.MethodPost, f.server.URL+path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	return f.do(client, request)
}

func (f *fixture) postJSON(path, body string) map[string]any {
	f.t.Helper()

	request, _ := http.NewRequest(http.MethodPost, f.server.URL+path, strings.NewReader(body))
	_, text := f.do(http.DefaultClient, request)
	result := map[string]any{}
	_ = json.Unmarshal([]byte(text), &result)

	return result
}

var verifier = strings.Repeat("v", 50)

func (f *fixture) authorizeQuery() url.Values {
	return url.Values{
		"client_id": {f.clientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"client-state"},
		"code_challenge": {ynabauth.Challenge(verifier)}, "code_challenge_method": {"S256"},
		"resource": {f.server.URL + "/mcp"},
	}
}

var requestField = regexp.MustCompile(`name="request" value="([^"]+)"`)

func (f *fixture) consentRequest() string {
	f.t.Helper()

	response, body := f.get(f.browser, "/oauth/authorize?"+f.authorizeQuery().Encode())
	match := requestField.FindStringSubmatch(body)

	if response.StatusCode != 200 || match == nil {
		f.t.Fatalf("no consent page: %d %s", response.StatusCode, body)
	}

	return match[1]
}

func location(t *testing.T, response *http.Response) *url.URL {
	t.Helper()

	target, err := response.Location()
	if err != nil {
		t.Fatalf("status %d without redirect: %v", response.StatusCode, err)
	}

	return target
}

// approve goes from the consent page to YNAB and returns YNAB's address.
func (f *fixture) approve(access string) *url.URL {
	f.t.Helper()

	response, _ := f.postForm(f.browser, "/oauth/authorize", url.Values{
		"request": {f.consentRequest()}, "decision": {"approve"}, "access": {access},
	})
	target := location(f.t, response)
	f.ynab.set(func() { f.ynab.challenge = target.Query().Get("code_challenge") })

	return target
}

func (f *fixture) finish(ynabURL *url.URL) url.Values {
	f.t.Helper()

	response, _ := f.get(f.browser, "/oauth/callback?code=ynab-code&state="+ynabURL.Query().Get("state"))
	target := location(f.t, response)

	if !strings.HasPrefix(target.String(), redirect+"?") || target.Query().Get("state") != "client-state" ||
		target.Query().Get("iss") != f.server.URL {
		f.t.Fatalf("wrong redirect to client: %s", target)
	}

	return target.Query()
}

func (f *fixture) tokenRequest(form url.Values) (int, map[string]any) {
	f.t.Helper()

	response, body := f.postForm(http.DefaultClient, "/oauth/token", form)
	result := map[string]any{}

	if err := json.Unmarshal([]byte(body), &result); err != nil {
		f.t.Fatalf("%v: %s", err, body)
	}

	return response.StatusCode, result
}

func (f *fixture) codeForm(code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "client_id": {f.clientID}, "redirect_uri": {redirect},
		"code": {code}, "code_verifier": {verifier}, "resource": {f.server.URL + "/mcp"},
	}
}

func (f *fixture) signIn(access string) (string, string) {
	f.t.Helper()

	status, tokens := f.tokenRequest(f.codeForm(f.finish(f.approve(access)).Get("code")))
	if status != 200 {
		f.t.Fatalf("no tokens: %v", tokens)
	}

	accessToken, _ := tokens["access_token"].(string)
	refreshToken, _ := tokens["refresh_token"].(string)

	return accessToken, refreshToken
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))

	return http.DefaultTransport.RoundTrip(r)
}

func (f *fixture) connect(token string) *mcp.ClientSession {
	f.t.Helper()

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{
			Endpoint: f.server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)},
			DisableStandaloneSSE: true,
		}, nil)
	if err != nil {
		f.t.Fatal(err)
	}

	f.t.Cleanup(func() { _ = session.Close() })

	return session
}

func (f *fixture) call(session *mcp.ClientSession, tool string, arguments map[string]any) (map[string]any, string) {
	f.t.Helper()

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		return nil, err.Error()
	}

	if result.IsError {
		content, _ := result.Content[0].(*mcp.TextContent)

		return nil, content.Text
	}

	raw, _ := json.Marshal(result.StructuredContent)
	output := map[string]any{}
	_ = json.Unmarshal(raw, &output)

	return output, ""
}

func (f *fixture) mcpStatus(token string) *http.Response {
	f.t.Helper()

	request, _ := http.NewRequest(http.MethodPost, f.server.URL+"/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")

	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	response, _ := f.do(http.DefaultClient, request)

	return response
}

func toolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()

	list, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}

	names := []string{}
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}

	return names
}

func TestReadOnlySession(t *testing.T) {
	f := setUp(t)

	target := f.approve("read")
	if target.Host != "app.ynab.com" || target.Query().Get("scope") != "read-only" {
		t.Fatalf("wrong YNAB address: %s", target)
	}

	_, tokens := f.tokenRequest(f.codeForm(f.finish(target).Get("code")))
	if tokens["scope"] != "ynab:read" {
		t.Fatalf("wrong scope: %v", tokens)
	}

	access, _ := tokens["access_token"].(string)
	session := f.connect(access)

	if names := toolNames(t, session); len(names) != 7 || slices.Contains(names, "create_account") {
		t.Fatalf("wrong tools: %v", names)
	}

	if _, problem := f.call(session, "create_account", map[string]any{"name": "x", "type": "cash", "balance": 1}); problem == "" {
		t.Fatal("a read-only session created an account")
	}

	if slices.Contains(f.ynab.calls, "POST /v1/budgets/last-used/accounts") {
		t.Fatal("a write reached YNAB")
	}
}

func TestWriteSession(t *testing.T) {
	f := setUp(t)

	target := f.approve("write")
	if target.Query().Has("scope") {
		t.Fatalf("wrong YNAB address: %s", target)
	}

	_, tokens := f.tokenRequest(f.codeForm(f.finish(target).Get("code")))
	access, _ := tokens["access_token"].(string)
	session := f.connect(access)

	if _, problem := f.call(session, "create_account", map[string]any{"name": "x", "type": "nope", "balance": 1}); !strings.Contains(problem, "type must be") {
		t.Fatalf("wrong type was accepted: %s", problem)
	}

	result, problem := f.call(session, "create_account", map[string]any{"name": "Card", "type": "creditCard", "balance": -12.34})
	if problem != "" || result["balance"] != -12.34 {
		t.Fatalf("%v %s", result, problem)
	}

	if last := f.ynab.bodies[len(f.ynab.bodies)-1]; last != `{"account":{"name":"Card","type":"creditCard","balance":-12340}}` {
		t.Fatalf("wrong payload: %s", last)
	}
}

func TestReadTools(t *testing.T) {
	f := setUp(t)
	access, _ := f.signIn("read")
	session := f.connect(access)

	if result, problem := f.call(session, "get_user", nil); result["id"] != userID {
		t.Fatalf("%v %s", result, problem)
	}

	result, problem := f.call(session, "list_accounts", nil)
	if accounts, _ := result["accounts"].([]any); len(accounts) != 2 {
		t.Fatalf("%v %s", result, problem)
	}

	result, problem = f.call(session, "get_budget", nil)
	raw, _ := json.Marshal(result["month"])

	month := struct {
		Ready      float64 `json:"ready_to_assign"`
		Categories []struct {
			Group   string
			Name    string
			Balance float64
		}
	}{}
	_ = json.Unmarshal(raw, &month)

	if problem != "" || month.Ready != 5 || len(month.Categories) != 1 ||
		month.Categories[0].Group != "Everyday" || month.Categories[0].Balance != -1.5 {
		t.Fatalf("%s %s", raw, problem)
	}

	for name, test := range map[string]struct {
		arguments map[string]any
		expected  []string
		matched   float64
	}{
		"all, newest first":  {nil, []string{"t4", "t2", "t3", "t1"}, 4},
		"paged":              {map[string]any{"limit": 1, "offset": 1}, []string{"t2"}, 4},
		"dates":              {map[string]any{"since_date": "2026-01-02", "until_date": "2026-01-03"}, []string{"t2", "t3"}, 2},
		"category in splits": {map[string]any{"category_id": groceries}, []string{"t3", "t1"}, 2},
		"search":             {map[string]any{"search": "corner"}, []string{"t1"}, 1},
		"uncategorized":      {map[string]any{"uncategorized_only": true}, []string{"t2"}, 1},
		"offset past end":    {map[string]any{"offset": 99}, []string{}, 4},
	} {
		t.Run(name, func(t *testing.T) {
			result, problem := f.call(session, "list_transactions", test.arguments)
			ids := []string{}

			list, _ := result["transactions"].([]any)
			for _, item := range list {
				fields, _ := item.(map[string]any)
				id, _ := fields["id"].(string)
				ids = append(ids, id)
			}

			if problem != "" || !slices.Equal(ids, test.expected) || result["matched"] != test.matched {
				t.Fatalf("%v %v %s", ids, result["matched"], problem)
			}
		})
	}
}

func TestToolArgumentsCannotChangeTheRequestPath(t *testing.T) {
	f := setUp(t)
	access, _ := f.signIn("read")
	session := f.connect(access)
	before := len(f.ynab.calls)

	for tool, arguments := range map[string]map[string]any{
		"list_accounts": {"budget_id": "../user"},
		"get_account":   {"account_id": accountID + "/../../x"},
		"get_budget":    {"budget_id": accountID + "?x=y"},
	} {
		if _, problem := f.call(session, tool, arguments); !strings.Contains(problem, "must be an ID") {
			t.Fatalf("%s: %s", tool, problem)
		}
	}

	if len(f.ynab.calls) != before {
		t.Fatal("a request reached YNAB")
	}
}

func TestToolErrors(t *testing.T) {
	f := setUp(t)
	access, _ := f.signIn("read")
	session := f.connect(access)

	f.ynab.set(func() { f.ynab.apiStatus = 429 })

	if _, problem := f.call(session, "list_accounts", nil); !strings.Contains(problem, "200 requests per hour") {
		t.Fatal(problem)
	}

	f.ynab.set(func() { f.ynab.apiStatus = 401 })

	if _, problem := f.call(session, "list_accounts", nil); !strings.Contains(problem, "sign in again") {
		t.Fatal(problem)
	}

	if response := f.mcpStatus(access); response.StatusCode != 401 {
		t.Fatalf("the grant should have ended, got %d", response.StatusCode)
	}
}

func TestMissingTokenPointsToMetadata(t *testing.T) {
	f := setUp(t)

	for _, token := range []string{"", "wrong", "ynab-access-1"} {
		response := f.mcpStatus(token)
		header := response.Header.Get("WWW-Authenticate")

		if response.StatusCode != 401 || !strings.Contains(header, f.server.URL+"/.well-known/oauth-protected-resource/mcp") {
			t.Fatalf("%d %s", response.StatusCode, header)
		}
	}

	_, body := f.get(http.DefaultClient, "/.well-known/oauth-protected-resource/mcp")
	if !strings.Contains(body, `"resource":"`+f.server.URL+`/mcp"`) {
		t.Fatal(body)
	}

	_, body = f.get(http.DefaultClient, "/.well-known/oauth-authorization-server")
	if !strings.Contains(body, `"issuer":"`+f.server.URL+`"`) {
		t.Fatal(body)
	}
}

func TestAuthorizeRejections(t *testing.T) {
	f := setUp(t)

	for name, test := range map[string]struct {
		key, value string
		// redirected tells whether the client may be told about the problem.
		redirected bool
	}{
		"unknown client":     {"client_id", "nope", false},
		"private client URL": {"client_id", "https://127.0.0.1/client.json", false},
		"other redirect":     {"redirect_uri", "https://evil.example/callback", false},
		"other path":         {"redirect_uri", redirect + "/x", false},
		"plain challenge":    {"code_challenge_method", "plain", true},
		"no challenge":       {"code_challenge", "", true},
		"implicit flow":      {"response_type", "token", true},
		"other resource":     {"resource", "https://other.example/mcp", true},
	} {
		t.Run(name, func(t *testing.T) {
			query := f.authorizeQuery()
			query.Set(test.key, test.value)

			response, _ := f.get(f.browser, "/oauth/authorize?"+query.Encode())
			if test.redirected {
				if target := location(t, response); target.Host != "localhost:9999" || target.Query().Get("error") == "" {
					t.Fatalf("wrong redirect: %s", target)
				}
			} else if response.StatusCode != 400 {
				t.Fatalf("got %d", response.StatusCode)
			}
		})
	}
}

func TestLoopbackPortMayDiffer(t *testing.T) {
	f := setUp(t)
	query := f.authorizeQuery()
	query.Set("redirect_uri", "http://localhost:1234/callback")

	if response, _ := f.get(f.browser, "/oauth/authorize?"+query.Encode()); response.StatusCode != 200 {
		t.Fatalf("got %d", response.StatusCode)
	}
}

func TestConsentPage(t *testing.T) {
	f := setUp(t)

	response, body := f.get(f.browser, "/oauth/authorize?"+f.authorizeQuery().Encode())
	if !strings.Contains(body, "&lt;b&gt;Test&lt;/b&gt;") || !strings.Contains(body, redirect) ||
		!strings.Contains(body, `value="read" checked`) {
		t.Fatal(body)
	}

	if !strings.Contains(response.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatal("the page can be framed")
	}
}

func TestConsentIsBoundToTheBrowserAndSingleUse(t *testing.T) {
	f := setUp(t)
	form := url.Values{"request": {f.consentRequest()}, "decision": {"approve"}, "access": {"read"}}

	if response, _ := f.postForm(newBrowser(), "/oauth/authorize", form); response.StatusCode != 400 {
		t.Fatalf("another browser approved: %d", response.StatusCode)
	}

	request, _ := http.NewRequest(http.MethodPost, f.server.URL+"/oauth/authorize", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Sec-Fetch-Site", "cross-site")

	if response, _ := f.do(f.browser, request); response.StatusCode != 403 {
		t.Fatalf("another site approved: %d", response.StatusCode)
	}

	if response, _ := f.postForm(f.browser, "/oauth/authorize", form); response.StatusCode != 302 {
		t.Fatalf("got %d", response.StatusCode)
	}

	if response, _ := f.postForm(f.browser, "/oauth/authorize", form); response.StatusCode != 400 {
		t.Fatalf("approved twice: %d", response.StatusCode)
	}
}

func TestCallbackStateIsBoundToTheBrowserAndSingleUse(t *testing.T) {
	f := setUp(t)
	path := "/oauth/callback?code=ynab-code&state=" + f.approve("read").Query().Get("state")

	if response, _ := f.get(newBrowser(), path); response.StatusCode != 400 {
		t.Fatalf("another browser finished the sign-in: %d", response.StatusCode)
	}

	if response, _ := f.get(f.browser, path); response.StatusCode != 302 {
		t.Fatalf("got %d", response.StatusCode)
	}

	if response, _ := f.get(f.browser, path); response.StatusCode != 400 {
		t.Fatalf("state worked twice: %d", response.StatusCode)
	}
}

func TestCancel(t *testing.T) {
	f := setUp(t)

	response, _ := f.postForm(f.browser, "/oauth/authorize", url.Values{"request": {f.consentRequest()}, "decision": {"deny"}})
	if target := location(t, response); target.Query().Get("error") != "access_denied" {
		t.Fatal(target)
	}
}

func TestAllowlist(t *testing.T) {
	f := setUp(t, "somebody-else")
	if result := f.finish(f.approve("read")); result.Get("error") != "access_denied" || result.Has("code") {
		t.Fatal(result)
	}

	f = setUp(t, userID)
	if access, _ := f.signIn("read"); f.mcpStatus(access).StatusCode != 200 {
		t.Fatal("an allowed user was refused")
	}
}

func TestCodeExchangeRejections(t *testing.T) {
	f := setUp(t)
	code := f.finish(f.approve("read")).Get("code")

	for key, value := range map[string]string{
		"client_id": "other", "redirect_uri": "http://localhost:1/other", "code_verifier": "wrong",
		"resource": "https://other.example", "grant_type": "password", "code": "wrong",
	} {
		form := f.codeForm(code)
		form.Set(key, value)

		if status, result := f.tokenRequest(form); status != 400 {
			t.Fatalf("wrong %s was accepted: %v", key, result)
		}
	}

	status, tokens := f.tokenRequest(f.codeForm(code))
	access, _ := tokens["access_token"].(string)

	if status != 200 || f.mcpStatus(access).StatusCode != 200 {
		t.Fatalf("the right request was refused: %v", tokens)
	}

	if status, _ := f.tokenRequest(f.codeForm(code)); status != 400 {
		t.Fatal("the code worked twice")
	}

	if f.mcpStatus(access).StatusCode != 401 {
		t.Fatal("replaying the code should revoke its tokens")
	}
}

func TestRefreshRotation(t *testing.T) {
	f := setUp(t)
	_, first := f.signIn("read")
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {"other"}, "refresh_token": {first}}

	if status, _ := f.tokenRequest(form); status != 400 {
		t.Fatal("another client used the refresh token")
	}

	form.Set("client_id", f.clientID)

	for range 2 { // the second time is a retry
		if status, result := f.tokenRequest(form); status != 200 {
			t.Fatal(result)
		}
	}

	_, tokens := f.tokenRequest(form)
	access, _ := tokens["access_token"].(string)
	f.store.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }

	if status, _ := f.tokenRequest(form); status != 400 {
		t.Fatal("an old refresh token was accepted")
	}

	if f.mcpStatus(access).StatusCode != 401 {
		t.Fatal("replaying a refresh token should revoke the grant")
	}
}

func TestYNABTokensAreRenewedOnce(t *testing.T) {
	f := setUp(t)
	f.ynab.expiresIn = 60
	access, _ := f.signIn("read")
	f.ynab.set(func() { f.ynab.expiresIn = 7200 })

	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			if status := f.mcpStatus(access).StatusCode; status != 200 {
				t.Errorf("got %d", status)
			}
		})
	}

	group.Wait()

	if f.ynab.refreshes != 1 {
		t.Fatalf("refreshed %d times", f.ynab.refreshes)
	}
}

func TestFailedRenewal(t *testing.T) {
	f := setUp(t)
	f.ynab.expiresIn = 60
	access, _ := f.signIn("read")

	f.ynab.set(func() { f.ynab.refreshError = "temporarily_unavailable" })

	if status := f.mcpStatus(access).StatusCode; status < 500 {
		t.Fatalf("an outage must not look like a bad token, got %d", status)
	}

	f.ynab.set(func() { f.ynab.refreshError = "invalid_grant" })

	if status := f.mcpStatus(access).StatusCode; status != 401 {
		t.Fatalf("got %d", status)
	}

	f.ynab.set(func() { f.ynab.refreshError = "" })

	if status := f.mcpStatus(access).StatusCode; status != 401 {
		t.Fatalf("the grant should be gone, got %d", status)
	}
}

func TestRevoke(t *testing.T) {
	f := setUp(t)
	access, refresh := f.signIn("read")

	f.postForm(http.DefaultClient, "/oauth/revoke", url.Values{"token": {refresh}, "client_id": {"other"}})

	if f.mcpStatus(access).StatusCode != 200 {
		t.Fatal("another client revoked the token")
	}

	f.postForm(http.DefaultClient, "/oauth/revoke", url.Values{"token": {refresh}, "client_id": {f.clientID}})

	if f.mcpStatus(access).StatusCode != 401 {
		t.Fatal("the token was not revoked")
	}
}

func TestDisconnect(t *testing.T) {
	f := setUp(t)
	access, _ := f.signIn("read")
	browserForm := url.Values{"method": {"browser"}}

	f.postForm(newBrowser(), "/disconnect", browserForm)

	if f.mcpStatus(access).StatusCode != 200 {
		t.Fatal("another browser disconnected the user")
	}

	if _, body := f.get(f.browser, "/disconnect"); !strings.Contains(body, "used in this browser: 1") {
		t.Fatal(body)
	}

	f.postForm(f.browser, "/disconnect", browserForm)

	if f.mcpStatus(access).StatusCode != 401 {
		t.Fatal("the user is still connected")
	}

	access, _ = f.signIn("read")
	f.browser = newBrowser() // cookies are lost, so YNAB identifies the user

	response, _ := f.postForm(f.browser, "/disconnect", url.Values{"method": {"ynab"}})
	target := location(t, response)
	f.ynab.set(func() { f.ynab.challenge = target.Query().Get("code_challenge") })

	if response, body := f.get(f.browser, "/oauth/callback?code=x&state="+target.Query().Get("state")); response.StatusCode != 200 {
		t.Fatal(body)
	}

	if f.mcpStatus(access).StatusCode != 401 {
		t.Fatal("the user is still connected")
	}
}

func TestPages(t *testing.T) {
	f := setUp(t)
	for _, path := range []string{"/", "/privacy", "/disconnect", "/healthz"} {
		if response, body := f.get(f.browser, path); response.StatusCode != 200 || body == "" {
			t.Fatalf("%s: %d", path, response.StatusCode)
		}
	}
}

func TestLoadConfig(t *testing.T) {
	valid := map[string]string{
		"PUBLIC_URL": "https://Budget.example.com/", "YNAB_CLIENT_ID": "id", "YNAB_CLIENT_SECRET": "secret",
		"ENCRYPTION_KEY":        base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"ALLOWED_YNAB_USER_IDS": "a, b,",
	}

	load := func(key, value string) (config, error) {
		return loadConfig(func(name string) string {
			if name == key {
				return value
			}

			return valid[name]
		})
	}

	result, err := load("", "")
	if err != nil || result.PublicURL != "https://budget.example.com" || !slices.Equal(result.AllowedUserIDs, []string{"a", "b"}) {
		t.Fatalf("%+v %v", result, err)
	}

	for _, test := range [][2]string{
		{"PUBLIC_URL", ""},
		{"PUBLIC_URL", "http://budget.example.com"},
		{"PUBLIC_URL", "https://example.com/budget"},
		{"YNAB_CLIENT_ID", ""},
		{"YNAB_CLIENT_SECRET", ""},
		{"ENCRYPTION_KEY", "c2hvcnQ="},
	} {
		if _, err := load(test[0], test[1]); err == nil {
			t.Fatalf("%s=%q was accepted", test[0], test[1])
		}
	}
}
