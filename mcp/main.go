// Command mcp-for-ynab is an MCP server for YNAB that several people can use,
// each signed in to their own YNAB account.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aaronellington/ynab-go/mcp/internal/authserver"
	"github.com/aaronellington/ynab-go/mcp/internal/store"
	"github.com/aaronellington/ynab-go/mcp/internal/tools"
	"github.com/aaronellington/ynab-go/mcp/internal/ynabauth"
	"github.com/aaronellington/ynab-go/ynab"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// version is set at build time.
var version = "dev"

const (
	// A full budget export can take YNAB a while.
	ynabTimeout   = 30 * time.Second
	purgeInterval = 10 * time.Minute
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	run := serve
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		run = checkHealth
	}

	if err := run(log); err != nil {
		log.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func serve(log *slog.Logger) error {
	settings, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	database, err := store.Open(settings.DatabasePath, settings.EncryptionKey)
	if err != nil {
		return err
	}

	defer func() {
		_ = database.Close()
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go purge(ctx, log, database)

	server := &http.Server{
		Addr:              settings.Listen,
		Handler:           newHandler(settings, database, http.DefaultTransport, log),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	failed := make(chan error, 1)

	go func() {
		failed <- server.ListenAndServe()
	}()

	log.Info("started", "version", version, "listen", settings.Listen, "public_url", settings.PublicURL)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	// The context is already done, so shutting down needs one of its own.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return server.Shutdown(shutdownCtx)
}

func purge(ctx context.Context, log *slog.Logger, database *store.Store) {
	ticker := time.NewTicker(purgeInterval)
	defer ticker.Stop()

	for {
		if err := database.Purge(ctx); err != nil && ctx.Err() == nil {
			log.Error("purge expired data", "error", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// newHandler wires everything up. All requests to YNAB go through transport.
func newHandler(
	settings config,
	database *store.Store,
	transport http.RoundTripper,
	log *slog.Logger,
) http.Handler {
	newYNAB := func(accessToken string) *ynab.Service {
		return ynab.New(accessToken, ynab.SetRoundTripper(transport), ynab.SetTimeout(ynabTimeout))
	}

	authServer := authserver.New(authserver.Config{
		PublicURL:      settings.PublicURL,
		AllowedUserIDs: settings.AllowedUserIDs,
		Contact:        settings.Contact,
		Store:          database,
		Log:            log,
		YNAB: &ynabauth.Client{
			ClientID:     settings.ClientID,
			ClientSecret: settings.ClientSecret,
			RedirectURI:  settings.PublicURL + "/oauth/callback",
			HTTPClient:   &http.Client{Transport: transport, Timeout: ynabTimeout},
		},
		UserID: func(ctx context.Context, accessToken string) (string, error) {
			response, err := newYNAB(accessToken).User().Get(ctx)

			return string(response.Data.Data.ID), err
		},
	})

	// Every request gets a server of its own, with the caller's YNAB token and
	// only the tools the caller may use.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		info := auth.TokenInfoFromContext(r.Context())
		if info == nil {
			return nil
		}

		accessToken, _ := info.Extra[authserver.YNABTokenKey].(string)
		grantID, _ := info.Extra[authserver.GrantIDKey].(string)
		canWrite := false

		for _, scope := range info.Scopes {
			canWrite = canWrite || scope == authserver.ScopeWrite
		}

		return tools.NewServer(version, tools.Session{
			YNAB:     newYNAB(accessToken),
			CanWrite: canWrite,
			Log:      log,
			SignedOut: func(ctx context.Context) {
				if err := authServer.EndGrant(context.WithoutCancel(ctx), grantID); err != nil {
					log.Error("end grant", "error", err)
				}
			},
		})
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		Logger:       log,
		// This guards servers without authentication against web pages. Here it
		// would only break reverse proxies that run on the same host.
		DisableLocalhostProtection: true,
	})

	requireToken := auth.RequireBearerToken(authServer.VerifyToken, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: settings.PublicURL + authserver.ResourceMetadataPath + authserver.ResourcePath,
		Scopes:              []string{authserver.ScopeRead},
	})

	mux := http.NewServeMux()
	authServer.Routes(mux)
	mux.Handle(authserver.ResourcePath, authserver.CORS(requireToken(mcpHandler)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := database.Ping(r.Context()); err != nil {
			log.Error("health check", "error", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)

			return
		}

		_, _ = w.Write([]byte("ok\n"))
	})

	return mux
}

// checkHealth lets the container check itself without a shell or curl.
func checkHealth(_ *slog.Logger) error {
	address := os.Getenv("LISTEN_ADDRESS")
	if address == "" {
		address = ":8080"
	}

	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}

	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	client := &http.Client{Timeout: 3 * time.Second}

	response, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}

	_ = response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return errors.New(fmt.Sprint("unhealthy: status ", response.StatusCode))
	}

	return nil
}
