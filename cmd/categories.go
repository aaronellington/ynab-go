package cmd

import (
	"github.com/aaronellington/ynab-go/ynab"
	"github.com/spf13/cobra"
)

var categoriesCmd = &cobra.Command{
	Use:   "categories",
	Short: "Work with categories",
}

var categoriesListCmd = &cobra.Command{
	Use:   "list <budget-id>",
	Short: "List the categories for a budget, grouped by category group",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service, err := newService()
		if err != nil {
			return err
		}

		response, err := service.Categories().List(cmd.Context(), ynab.BudgetID(args[0]), nil)
		if err != nil {
			return err
		}

		return printJSON(response)
	},
}

func init() {
	categoriesCmd.AddCommand(categoriesListCmd)
	rootCmd.AddCommand(categoriesCmd)
}
