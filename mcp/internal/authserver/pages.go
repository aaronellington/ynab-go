package authserver

import (
	"html/template"
	"net/http"

	"github.com/aaronellington/ynab-go/mcp/internal/store"
)

const pageLayout = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · MCP for YNAB</title>
<style nonce="{{.Nonce}}">
:root { color-scheme: light dark; }
body { font: 1rem/1.5 system-ui, sans-serif; max-width: 36rem; margin: 3rem auto; padding: 0 1rem; }
h1 { font-size: 1.5rem; }
dt { font-weight: 600; margin-top: .75rem; }
dd { margin: 0; overflow-wrap: anywhere; }
fieldset { margin: 1.5rem 0; }
label { display: block; padding: .25rem 0; }
button { font: inherit; padding: .5rem 1rem; margin-right: .5rem; }
footer { border-top: 1px solid; margin-top: 3rem; padding-top: 1rem; font-size: .8rem; }
</style>
</head>
<body>
<main>
<h1>{{.Title}}</h1>
{{template "content" .}}
</main>
<footer>
<p><a href="/">Home</a> · <a href="/privacy">Privacy policy</a> · <a href="/disconnect">Disconnect and delete data</a></p>
<p>We are not affiliated, associated, or in any way officially connected with YNAB or any of its subsidiaries or affiliates. The official YNAB website can be found at <a href="https://www.ynab.com">https://www.ynab.com</a>.</p>
</footer>
</body>
</html>`

const homeContent = `{{define "content"}}
<p>This server lets an AI assistant work with your YNAB budgets. Add this address to an MCP client, then sign in when it asks you to:</p>
<p><code>{{.Data}}</code></p>
{{end}}`

const consentContent = `{{define "content"}}
<p>An app is asking to use your YNAB data through this server. Only continue if you just started this from an app you trust.</p>
<dl>
<dt>App name, as given by the app</dt><dd>{{.Data.Client.Name}}</dd>
{{if .Data.ClientURL}}<dt>App identity</dt><dd>{{.Data.ClientURL}}</dd>{{end}}
<dt>You will be sent back to</dt><dd>{{.Data.RedirectURI}}</dd>
</dl>
<p>The app, and any AI provider it uses, will receive the budget data it asks for.</p>
<form method="post" action="/oauth/authorize">
<input type="hidden" name="request" value="{{.Data.Request}}">
<fieldset>
<legend>Access</legend>
<label><input type="radio" name="access" value="read" checked> Read only: view budgets, accounts and transactions</label>
<label><input type="radio" name="access" value="write"> Read and write: also create accounts</label>
</fieldset>
<button name="decision" value="approve">Continue to YNAB</button>
<button name="decision" value="deny">Cancel</button>
</form>
{{end}}`

const messageContent = `{{define "content"}}<p>{{.Data}}</p>{{end}}`

const disconnectContent = `{{define "content"}}
<p>Disconnecting deletes your sign-ins and YNAB tokens from this server. Every connected app loses access.</p>
{{if .Data}}
<p>Connections for the YNAB account used in this browser: {{.Data}}</p>
<form method="post" action="/disconnect"><button name="method" value="browser">Disconnect and delete</button></form>
{{else}}
<p>This browser has no connections. If you connected from another browser, sign in to YNAB so that we can find them.</p>
<form method="post" action="/disconnect"><button name="method" value="ynab">Sign in to YNAB, disconnect and delete</button></form>
{{end}}
<p>You can also withdraw access in YNAB, under Account Settings.</p>
{{end}}`

const privacyContent = `{{define "content"}}
<p>Last updated: December 28, 2026</p>
<h2>What this server uses</h2>
<p>With your permission, it reads your YNAB budgets, accounts and transactions to answer requests from the apps you connect. If you choose read and write access, it can also create accounts. It never sees your YNAB password or bank credentials.</p>
<h2>What it stores</h2>
<p>It stores your YNAB user ID, the apps you connected, and the YNAB access tokens, which are encrypted. Budget data is passed on when requested and is not stored.</p>
<h2>Who receives your data</h2>
<p>Budget data goes to the apps you connect and approve. Those apps usually pass it to an AI provider, under their own privacy policies. Your data is not otherwise shared with any third party, and it is not sold.</p>
<h2>How long it is kept</h2>
<p>A connection is deleted after 90 days without use. You can delete everything at any time on the <a href="/disconnect">disconnect page</a>.</p>
{{if .Data}}<h2>Contact</h2><p>This server is run by {{.Data}}.</p>{{end}}
{{end}}`

func parsePage(content string) *template.Template {
	return template.Must(template.Must(template.New("page").Parse(pageLayout)).Parse(content))
}

var (
	homePage       = parsePage(homeContent)
	consentPage    = parsePage(consentContent)
	messagePage    = parsePage(messageContent)
	disconnectPage = parsePage(disconnectContent)
	privacyPage    = parsePage(privacyContent)
)

type consentData struct {
	Client      store.Client
	ClientURL   string
	RedirectURI string
	Request     string
}

func (s *Server) render(w http.ResponseWriter, status int, page *template.Template, title string, data any) {
	nonce := store.RandomToken()
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	// form-action is left out on purpose: browsers apply it to the redirects
	// after a form too, which here lead to YNAB and then to the client.
	header.Set("Content-Security-Policy",
		"default-src 'none'; base-uri 'none'; frame-ancestors 'none'; style-src 'nonce-"+nonce+"'")
	w.WriteHeader(status)

	if err := page.Execute(w, map[string]any{"Title": title, "Nonce": nonce, "Data": data}); err != nil {
		s.log.Error("render page", "error", err)
	}
}

func (s *Server) message(w http.ResponseWriter, status int, title, text string) {
	s.render(w, status, messagePage, title, text)
}
