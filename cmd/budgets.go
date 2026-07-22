package cmd

import (
	"github.com/aaronellington/ynab-go/ynab"
	"github.com/spf13/cobra"
)

var budgetsIncludeAccounts bool

var budgetsCmd = &cobra.Command{
	Use:   "budgets",
	Short: "Work with budgets",
}

var budgetsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List budgets",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Budgets().List(cmd.Context(), budgetsIncludeAccounts)
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

var budgetsGetCmd = &cobra.Command{
	Use:   "get <budget-id>",
	Short: "Get a single budget with all related entities",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Budgets().Get(cmd.Context(), ynab.BudgetID(args[0]), nil)
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

var budgetsSettingsCmd = &cobra.Command{
	Use:   "settings <budget-id>",
	Short: "Get the settings for a budget",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Budgets().Settings(cmd.Context(), ynab.BudgetID(args[0]))
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

func init() {
	budgetsListCmd.Flags().BoolVar(
		&budgetsIncludeAccounts,
		"include-accounts",
		false,
		"include the list of budget accounts",
	)

	budgetsCmd.AddCommand(budgetsListCmd, budgetsGetCmd, budgetsSettingsCmd)
	rootCmd.AddCommand(budgetsCmd)
}
