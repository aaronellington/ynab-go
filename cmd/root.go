package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"

	"github.com/aaronellington/ynab-go/ynab"
	"github.com/spf13/cobra"
)

var accessToken string

var rootCmd = &cobra.Command{
	Use:   "ynab",
	Short: "Interact with the YNAB API from the command line",
	Long: "ynab is a command line client for the YNAB (You Need A Budget) API.\n\n" +
		"It requires a personal access token, which can be provided with the --token\n" +
		"flag or the YNAB_TOKEN environment variable. Create one at\n" +
		"https://app.ynab.com/settings/developer.",
	SilenceUsage: true,
}

// Execute runs the root command, wiring in a context that is cancelled on
// interrupt so in-flight requests are abandoned cleanly.
func Execute() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := rootCmd.ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVar(
		&accessToken,
		"token",
		"",
		"YNAB personal access token (defaults to the YNAB_TOKEN environment variable)",
	)
}

// newService builds a YNAB client from the --token flag, falling back to the
// YNAB_TOKEN environment variable.
func newService() (*ynab.Service, error) {
	token := accessToken
	if token == "" {
		token = os.Getenv("YNAB_TOKEN")
	}

	if token == "" {
		return nil, errors.New("no access token provided: set --token or the YNAB_TOKEN environment variable")
	}

	return ynab.New(token), nil
}

// printJSON writes v to stdout as indented JSON.
func printJSON(v any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")

	return encoder.Encode(v)
}
