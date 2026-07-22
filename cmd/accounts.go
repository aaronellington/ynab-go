package cmd

import (
	"github.com/aaronellington/ynab-go/ynab"
	"github.com/spf13/cobra"
)

var accountsCmd = &cobra.Command{
	Use:   "accounts",
	Short: "Work with accounts",
}

var accountsListCmd = &cobra.Command{
	Use:   "list <budget-id>",
	Short: "List the accounts for a budget",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Accounts().List(cmd.Context(), ynab.BudgetID(args[0]), nil)
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

var accountsGetCmd = &cobra.Command{
	Use:   "get <budget-id> <account-id>",
	Short: "Get a single account",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Accounts().Get(cmd.Context(), ynab.BudgetID(args[0]), ynab.AccountID(args[1]))
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

func init() {
	accountsCmd.AddCommand(accountsListCmd, accountsGetCmd)
	rootCmd.AddCommand(accountsCmd)
}
