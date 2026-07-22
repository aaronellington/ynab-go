package cmd

import (
	"github.com/aaronellington/ynab-go/ynab"
	"github.com/spf13/cobra"
)

var payeesCmd = &cobra.Command{
	Use:   "payees",
	Short: "Work with payees",
}

var payeesListCmd = &cobra.Command{
	Use:   "list <budget-id>",
	Short: "List the payees for a budget",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Payees().List(cmd.Context(), ynab.BudgetID(args[0]), nil)
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

func init() {
	payeesCmd.AddCommand(payeesListCmd)
	rootCmd.AddCommand(payeesCmd)
}
