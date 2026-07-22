package cmd

import (
	"github.com/aaronellington/ynab-go/ynab"
	"github.com/spf13/cobra"
)

var monthsCmd = &cobra.Command{
	Use:   "months",
	Short: "Work with budget months",
}

var monthsListCmd = &cobra.Command{
	Use:   "list <budget-id>",
	Short: "List the months for a budget",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Months().List(cmd.Context(), ynab.BudgetID(args[0]), nil)
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

var monthsGetCmd = &cobra.Command{
	Use:   "get <budget-id> <month>",
	Short: "Get a single budget month (month may be \"current\" or an ISO date like 2024-01-01)",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Months().Get(cmd.Context(), ynab.BudgetID(args[0]), args[1])
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

func init() {
	monthsCmd.AddCommand(monthsListCmd, monthsGetCmd)
	rootCmd.AddCommand(monthsCmd)
}
