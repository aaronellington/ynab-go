package cmd

import (
	"github.com/aaronellington/ynab-go/ynab"
	"github.com/spf13/cobra"
)

var transactionsCmd = &cobra.Command{
	Use:   "transactions",
	Short: "Work with transactions",
}

var transactionsListCmd = &cobra.Command{
	Use:   "list <budget-id>",
	Short: "List the transactions for a budget",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Transactions().List(cmd.Context(), ynab.BudgetID(args[0]), nil)
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

var transactionsGetCmd = &cobra.Command{
	Use:   "get <budget-id> <transaction-id>",
	Short: "Get a single transaction",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Transactions().Get(cmd.Context(), ynab.BudgetID(args[0]), ynab.TransactionID(args[1]))
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

func init() {
	transactionsCmd.AddCommand(transactionsListCmd, transactionsGetCmd)
	rootCmd.AddCommand(transactionsCmd)
}
