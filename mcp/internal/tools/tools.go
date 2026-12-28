// Package tools exposes the ynab library as MCP tools. Results are trimmed to
// what a model needs, with amounts in currency units rather than milliunits.
package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aaronellington/ynab-go/ynab"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	lastUsedBudget = "last-used"
	defaultLimit   = 50
	maxLimit       = 200
	maxBalance     = 1e12
)

// IDs end up in the path of a YNAB request, so nothing else may pass.
var idPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

var accountTypes = []ynab.AccountType{
	ynab.AccountTypeChecking, ynab.AccountTypeSavings, ynab.AccountTypeCash, ynab.AccountTypeCreditCard,
	ynab.AccountTypeLineOfCredit, ynab.AccountTypeOtherAsset, ynab.AccountTypeOtherLiability,
	ynab.AccountTypeMortgage, ynab.AccountTypeAutoLoan, ynab.AccountTypeStudentLoan,
	ynab.AccountTypePersonalLoan, ynab.AccountTypeMedicalDebt, ynab.AccountTypeOtherDebt,
}

// Session is the signed-in user that a server acts for.
type Session struct {
	YNAB     *ynab.Service
	CanWrite bool
	// SignedOut is called when YNAB no longer accepts the access token.
	SignedOut func(ctx context.Context)
	Log       *slog.Logger
}

type handlers struct{ Session }

// NewServer returns an MCP server with the tools the session may use.
func NewServer(version string, session Session) *mcp.Server {
	h := &handlers{session}
	server := mcp.NewServer(&mcp.Implementation{
		Name: "mcp-for-ynab", Title: "MCP for YNAB", Version: version,
	}, &mcp.ServerOptions{
		Instructions: "Access to the user's YNAB budgets. Amounts are in the budget's currency; outflows and debts are negative. " +
			"YNAB allows 200 requests per hour, so reuse results where possible.",
	})

	add(h, server, "get_user", "Get the ID of the signed-in YNAB user.", h.getUser)
	add(h, server, "list_budgets", "List the user's budgets with their IDs and currencies.", h.listBudgets)
	add(h, server, "get_budget",
		"Summarize one month of a budget: income, amount left to assign, and what was assigned, spent and is available in each category. "+
			"A negative category balance means it is overspent.", h.getBudget)
	add(h, server, "get_budget_settings", "Get the date and currency format of a budget.", h.getBudgetSettings)
	add(h, server, "list_accounts", "List the accounts of a budget with their balances.", h.listAccounts)
	add(h, server, "get_account", "Get one account of a budget.", h.getAccount)
	add(h, server, "list_transactions",
		"Search the transactions of a budget, newest first. All filters are optional and combined.", h.listTransactions)

	if session.CanWrite {
		notDestructive := false
		register(h, server, &mcp.Tool{
			Name:        "create_account",
			Description: "Create a new account in a budget. It cannot be deleted with these tools, so confirm the details with the user first.",
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive},
		}, h.createAccount)
	}

	return server
}

type handler[In, Out any] func(context.Context, In) (Out, error)

func add[In, Out any](h *handlers, server *mcp.Server, name, description string, handle handler[In, Out]) {
	register(h, server, &mcp.Tool{
		Name:        name,
		Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, handle)
}

func register[In, Out any](h *handlers, server *mcp.Server, tool *mcp.Tool, handle handler[In, Out]) {
	mcp.AddTool(server, tool, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		out, err := handle(ctx, in)
		if err != nil {
			err = h.explain(ctx, tool.Name, err)
		}

		return nil, out, err
	})
}

// inputError is a mistake in the arguments, which the model can correct.
type inputError string

func (e inputError) Error() string { return string(e) }

func (h *handlers) explain(ctx context.Context, tool string, err error) error {
	var input inputError
	if errors.As(err, &input) {
		return err
	}

	var response ynab.ErrorResponse
	if !errors.As(err, &response) || response.HTTPResponse == nil {
		h.Log.Error("tool failed", "tool", tool, "error", err)

		return errors.New("YNAB could not be reached or gave an unexpected answer, try again later")
	}

	switch response.HTTPResponse.StatusCode {
	case http.StatusUnauthorized:
		h.SignedOut(ctx)

		return errors.New("the YNAB sign-in has ended, the user must reconnect this server and sign in again")
	case http.StatusForbidden:
		return fmt.Errorf("YNAB does not allow this: %s", response.ErrorDetail.Detail)
	case http.StatusNotFound:
		return errors.New("YNAB found nothing with this ID")
	case http.StatusTooManyRequests:
		return errors.New("YNAB's limit of 200 requests per hour is reached, wait before trying again")
	default:
		h.Log.Warn("YNAB error", "tool", tool, "status", response.HTTPResponse.StatusCode, "id", response.ErrorDetail.ID)

		return fmt.Errorf("YNAB refused the request: %s", response.ErrorDetail.Detail)
	}
}

func budgetID(id string) (ynab.BudgetID, error) {
	if id == "" || id == lastUsedBudget {
		return lastUsedBudget, nil
	}

	return checkID[ynab.BudgetID]("budget_id", id)
}

func checkID[T ~string](field, id string) (T, error) {
	if !idPattern.MatchString(id) {
		return "", inputError(field + " must be an ID from one of the other tools, like 01234567-89ab-cdef-0123-456789abcdef")
	}

	return T(id), nil
}

func amount(value ynab.Milliunits) float64 { return float64(value) / 1000 }

func optionalAmount(value *ynab.Milliunits) *float64 {
	if value == nil {
		return nil
	}

	converted := amount(*value)

	return &converted
}

func text(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

type none struct{}

type budgetInput struct {
	BudgetID string `json:"budget_id,omitempty" jsonschema:"ID of the budget. Defaults to the one used last."`
}

type user struct {
	ID string `json:"id"`
}

func (h *handlers) getUser(ctx context.Context, _ none) (user, error) {
	response, err := h.YNAB.User().Get(ctx)

	return user{ID: string(response.Data.Data.ID)}, err
}

type budget struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Currency       string `json:"currency,omitempty"`
	FirstMonth     string `json:"first_month"`
	LastMonth      string `json:"last_month"`
	LastModifiedOn string `json:"last_modified_on"`
}

type budgetList struct {
	Budgets []budget `json:"budgets"`
}

func newBudget(summary ynab.BudgetSummary) budget {
	result := budget{
		ID:             string(summary.ID),
		Name:           summary.Name,
		FirstMonth:     summary.FirstMonth,
		LastMonth:      summary.LastMonth,
		LastModifiedOn: summary.LastModifiedOn.Format(time.RFC3339),
	}
	if summary.CurrencyFormat != nil {
		result.Currency = summary.CurrencyFormat.IsoCode
	}

	return result
}

func (h *handlers) listBudgets(ctx context.Context, _ none) (budgetList, error) {
	response, err := h.YNAB.Budgets().List(ctx, false)
	result := budgetList{Budgets: []budget{}}

	for _, summary := range response.Data.Budgets {
		result.Budgets = append(result.Budgets, newBudget(summary))
	}

	return result, err
}

type getBudgetInput struct {
	budgetInput
	Month string `json:"month,omitempty" jsonschema:"Month to summarize, as YYYY-MM. Defaults to the current month."`
}

type category struct {
	ID              string   `json:"id"`
	Group           string   `json:"group"`
	Name            string   `json:"name"`
	Assigned        float64  `json:"assigned"`
	Activity        float64  `json:"activity"`
	Balance         float64  `json:"balance"`
	GoalType        string   `json:"goal_type,omitempty"`
	GoalTarget      *float64 `json:"goal_target,omitempty"`
	GoalUnderfunded *float64 `json:"goal_underfunded,omitempty"`
}

type monthSummary struct {
	Month         string     `json:"month"`
	Income        float64    `json:"income"`
	Assigned      float64    `json:"assigned"`
	Activity      float64    `json:"activity"`
	ReadyToAssign float64    `json:"ready_to_assign"`
	AgeOfMoney    *int32     `json:"age_of_money,omitempty"`
	Categories    []category `json:"categories"`
}

type budgetDetail struct {
	Budget budget       `json:"budget"`
	Month  monthSummary `json:"month"`
}

func (h *handlers) getBudget(ctx context.Context, in getBudgetInput) (budgetDetail, error) {
	id, err := budgetID(in.BudgetID)
	if err != nil {
		return budgetDetail{}, err
	}

	month := time.Now().Format("2006-01")
	if in.Month != "" {
		if _, err := time.Parse("2006-01", in.Month); err != nil {
			return budgetDetail{}, inputError("month must look like 2026-01")
		}

		month = in.Month
	}

	response, err := h.YNAB.Budgets().Get(ctx, id, nil)
	if err != nil {
		return budgetDetail{}, err
	}

	source := response.Data.Budget

	index := slices.IndexFunc(source.Months, func(candidate ynab.MonthDetail) bool {
		return candidate.Month == month+"-01" && !candidate.Deleted
	})
	if index < 0 {
		return budgetDetail{}, inputError(fmt.Sprintf(
			"the budget has no month %s, it covers %s to %s", month, source.FirstMonth, source.LastMonth))
	}

	groups := map[ynab.CategoryGroupID]string{}
	for _, group := range source.CategoryGroups {
		groups[group.ID] = group.Name
	}

	found := source.Months[index]
	summary := monthSummary{
		Month:         month,
		Income:        amount(found.Income),
		Assigned:      amount(found.Budgeted),
		Activity:      amount(found.Activity),
		ReadyToAssign: amount(found.ToBeBudgeted),
		AgeOfMoney:    found.AgeOfMoney,
		Categories:    []category{},
	}

	for _, item := range found.Categories {
		// A hidden category can still hold money or be overspent.
		if item.Deleted || (item.Hidden && item.Budgeted == 0 && item.Activity == 0 && item.Balance == 0) {
			continue
		}

		converted := category{
			ID:              string(item.ID),
			Group:           groups[item.CategoryGroupID],
			Name:            item.Name,
			Assigned:        amount(item.Budgeted),
			Activity:        amount(item.Activity),
			Balance:         amount(item.Balance),
			GoalTarget:      optionalAmount(item.GoalTarget),
			GoalUnderfunded: optionalAmount(item.GoalUnderFunded),
		}
		if converted.Group == "" {
			converted.Group = item.CategoryGroupName
		}

		if item.GoalType != nil {
			converted.GoalType = string(*item.GoalType)
		} else {
			converted.GoalTarget = nil
		}

		summary.Categories = append(summary.Categories, converted)
	}

	return budgetDetail{Budget: newBudget(source.BudgetSummary), Month: summary}, nil
}

type budgetSettings struct {
	DateFormat     string `json:"date_format,omitempty"`
	Currency       string `json:"currency,omitempty"`
	CurrencySymbol string `json:"currency_symbol,omitempty"`
	ExampleAmount  string `json:"example_amount,omitempty"`
}

func (h *handlers) getBudgetSettings(ctx context.Context, in budgetInput) (budgetSettings, error) {
	id, err := budgetID(in.BudgetID)
	if err != nil {
		return budgetSettings{}, err
	}

	response, err := h.YNAB.Budgets().Settings(ctx, id)
	result := budgetSettings{}

	if format := response.Data.Settings.DateFormat; format != nil {
		result.DateFormat = format.Format
	}

	if format := response.Data.Settings.CurrencyFormat; format != nil {
		result.Currency = format.IsoCode
		result.CurrencySymbol = format.CurrencySymbol
		result.ExampleAmount = format.ExampleFormat
	}

	return result, err
}

type account struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Type             string  `json:"type"`
	OnBudget         bool    `json:"on_budget"`
	Closed           bool    `json:"closed"`
	Note             string  `json:"note,omitempty"`
	Balance          float64 `json:"balance"`
	ClearedBalance   float64 `json:"cleared_balance"`
	UnclearedBalance float64 `json:"uncleared_balance"`
	LastReconciledAt string  `json:"last_reconciled_at,omitempty"`
	ImportError      bool    `json:"import_error,omitempty"`
}

func newAccount(source ynab.Account) account {
	result := account{
		ID:               string(source.ID),
		Name:             source.Name,
		Type:             string(source.Type),
		OnBudget:         source.OnBudget,
		Closed:           source.Closed,
		Note:             text(source.Note),
		Balance:          amount(source.Balance),
		ClearedBalance:   amount(source.ClearedBalance),
		UnclearedBalance: amount(source.UnclearedBalance),
		ImportError:      source.DirectImportInError,
	}
	if source.LastReconciledAt != nil {
		result.LastReconciledAt = source.LastReconciledAt.Format(time.RFC3339)
	}

	return result
}

type listAccountsInput struct {
	budgetInput
	IncludeClosed bool `json:"include_closed,omitempty" jsonschema:"Also list closed accounts."`
}

type accountList struct {
	Accounts []account `json:"accounts"`
}

func (h *handlers) listAccounts(ctx context.Context, in listAccountsInput) (accountList, error) {
	id, err := budgetID(in.BudgetID)
	if err != nil {
		return accountList{}, err
	}

	response, err := h.YNAB.Accounts().List(ctx, id, nil)
	result := accountList{Accounts: []account{}}

	for _, source := range response.Data.Accounts {
		if !source.Deleted && (in.IncludeClosed || !source.Closed) {
			result.Accounts = append(result.Accounts, newAccount(source))
		}
	}

	return result, err
}

type getAccountInput struct {
	budgetInput
	AccountID string `json:"account_id" jsonschema:"ID of the account."`
}

func (h *handlers) getAccount(ctx context.Context, in getAccountInput) (account, error) {
	budget, err := budgetID(in.BudgetID)
	if err != nil {
		return account{}, err
	}

	id, err := checkID[ynab.AccountID]("account_id", in.AccountID)
	if err != nil {
		return account{}, err
	}

	response, err := h.YNAB.Accounts().Get(ctx, budget, id)

	return newAccount(response.Data.Account), err
}

type createAccountInput struct {
	budgetInput
	Name    string  `json:"name" jsonschema:"Name of the account."`
	Type    string  `json:"type" jsonschema:"One of checking, savings, cash, creditCard, lineOfCredit, otherAsset, otherLiability, mortgage, autoLoan, studentLoan, personalLoan, medicalDebt, otherDebt."`
	Balance float64 `json:"balance" jsonschema:"Current balance in the budget's currency. Negative for money owed."`
}

func (h *handlers) createAccount(ctx context.Context, in createAccountInput) (account, error) {
	id, err := budgetID(in.BudgetID)
	if err != nil {
		return account{}, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return account{}, inputError("name must not be empty")
	}

	accountType := ynab.AccountType(in.Type)
	if !slices.Contains(accountTypes, accountType) {
		return account{}, inputError(fmt.Sprintf("type must be one of %v", accountTypes))
	}

	if math.Abs(in.Balance) > maxBalance {
		return account{}, inputError("balance is too large")
	}

	response, err := h.YNAB.Accounts().Create(ctx, id, ynab.SaveAccount{
		Name:    name,
		Type:    accountType,
		Balance: ynab.Milliunits(math.Round(in.Balance * 1000)),
	})

	return newAccount(response.Data.Account), err
}

type listTransactionsInput struct {
	budgetInput
	SinceDate         string `json:"since_date,omitempty" jsonschema:"Earliest date, as YYYY-MM-DD."`
	UntilDate         string `json:"until_date,omitempty" jsonschema:"Latest date, as YYYY-MM-DD."`
	AccountID         string `json:"account_id,omitempty" jsonschema:"Only this account."`
	CategoryID        string `json:"category_id,omitempty" jsonschema:"Only this category, including parts of split transactions."`
	Search            string `json:"search,omitempty" jsonschema:"Text to find in the payee, category or memo."`
	UncategorizedOnly bool   `json:"uncategorized_only,omitempty" jsonschema:"Only transactions that still need a category."`
	UnapprovedOnly    bool   `json:"unapproved_only,omitempty" jsonschema:"Only transactions that still need approval."`
	Limit             int    `json:"limit,omitempty" jsonschema:"How many to return, 50 by default and 200 at most."`
	Offset            int    `json:"offset,omitempty" jsonschema:"How many to skip, for reading further results."`
}

type split struct {
	Amount   float64 `json:"amount"`
	Payee    string  `json:"payee,omitempty"`
	Category string  `json:"category,omitempty"`
	Memo     string  `json:"memo,omitempty"`
}

type transaction struct {
	ID       string  `json:"id"`
	Date     string  `json:"date"`
	Amount   float64 `json:"amount"`
	Payee    string  `json:"payee,omitempty"`
	Category string  `json:"category,omitempty"`
	Account  string  `json:"account"`
	Memo     string  `json:"memo,omitempty"`
	Status   string  `json:"status"`
	Approved bool    `json:"approved"`
	Transfer bool    `json:"transfer,omitempty"`
	Flag     string  `json:"flag,omitempty"`
	Splits   []split `json:"splits,omitempty"`
}

type transactionList struct {
	Transactions []transaction `json:"transactions"`
	Matched      int           `json:"matched" jsonschema:"How many transactions match the filters in total."`
	HasMore      bool          `json:"has_more"`
}

func (in listTransactionsInput) validate() error {
	for field, date := range map[string]string{"since_date": in.SinceDate, "until_date": in.UntilDate} {
		if date == "" {
			continue
		}

		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return inputError(field + " must look like 2026-01-31")
		}
	}

	if in.Limit < 0 || in.Limit > maxLimit || in.Offset < 0 {
		return inputError(fmt.Sprintf("limit must be between 1 and %d and offset must not be negative", maxLimit))
	}

	return nil
}

func (in listTransactionsInput) matches(source ynab.TransactionDetail) bool {
	if source.Deleted ||
		(in.SinceDate != "" && source.Date < in.SinceDate) ||
		(in.UntilDate != "" && source.Date > in.UntilDate) ||
		(in.AccountID != "" && !strings.EqualFold(string(source.AccountID), in.AccountID)) ||
		(in.UnapprovedOnly && source.Approved) {
		return false
	}

	parts := activeSplits(source)

	if in.CategoryID != "" {
		is := func(id *ynab.CategoryID) bool {
			return id != nil && strings.EqualFold(string(*id), in.CategoryID)
		}
		if !is(source.CategoryID) && !slices.ContainsFunc(parts, func(part ynab.SubTransaction) bool {
			return is(part.CategoryID)
		}) {
			return false
		}
	}

	if in.UncategorizedOnly {
		missing := source.CategoryID == nil && source.TransferAccountID == nil
		if len(parts) > 0 {
			missing = slices.ContainsFunc(parts, func(part ynab.SubTransaction) bool {
				return part.CategoryID == nil && part.TransferAccountID == nil
			})
		}

		if !missing {
			return false
		}
	}

	if in.Search == "" {
		return true
	}

	fields := []string{text(source.PayeeName), text(source.CategoryName), text(source.Memo)}
	for _, part := range parts {
		fields = append(fields, text(part.PayeeName), text(part.CategoryName), text(part.Memo))
	}

	search := strings.ToLower(in.Search)

	return slices.ContainsFunc(fields, func(field string) bool {
		return strings.Contains(strings.ToLower(field), search)
	})
}

func activeSplits(source ynab.TransactionDetail) []ynab.SubTransaction {
	parts := []ynab.SubTransaction{}

	for _, part := range source.SubTransaction {
		if !part.Deleted {
			parts = append(parts, part)
		}
	}

	return parts
}

func newTransaction(source ynab.TransactionDetail) transaction {
	result := transaction{
		ID:       string(source.ID),
		Date:     source.Date,
		Amount:   amount(source.Amount),
		Payee:    text(source.PayeeName),
		Category: text(source.CategoryName),
		Account:  source.AccountName,
		Memo:     text(source.Memo),
		Status:   string(source.TransactionStatus),
		Approved: source.Approved,
		Transfer: source.TransferAccountID != nil,
		Flag:     string(source.FlagColor),
	}
	for _, part := range activeSplits(source) {
		result.Splits = append(result.Splits, split{
			Amount:   amount(part.Amount),
			Payee:    text(part.PayeeName),
			Category: text(part.CategoryName),
			Memo:     text(part.Memo),
		})
	}

	return result
}

func (h *handlers) listTransactions(ctx context.Context, in listTransactionsInput) (transactionList, error) {
	id, err := budgetID(in.BudgetID)
	if err != nil {
		return transactionList{}, err
	}

	if err := in.validate(); err != nil {
		return transactionList{}, err
	}

	// Tracking accounts have no categories, so nothing is missing there.
	tracking := map[ynab.AccountID]bool{}

	if in.UncategorizedOnly {
		accounts, err := h.YNAB.Accounts().List(ctx, id, nil)
		if err != nil {
			return transactionList{}, err
		}

		for _, item := range accounts.Data.Accounts {
			tracking[item.ID] = !item.OnBudget
		}
	}

	response, err := h.YNAB.Transactions().List(ctx, id)
	if err != nil {
		return transactionList{}, err
	}

	matched := []ynab.TransactionDetail{}

	for _, source := range response.Data.Transactions {
		if in.matches(source) && !tracking[source.AccountID] {
			matched = append(matched, source)
		}
	}

	slices.SortStableFunc(matched, func(a, b ynab.TransactionDetail) int {
		return strings.Compare(b.Date, a.Date)
	})

	limit := in.Limit
	if limit == 0 {
		limit = defaultLimit
	}

	start := min(in.Offset, len(matched))
	end := min(start+limit, len(matched))
	result := transactionList{
		Transactions: []transaction{},
		Matched:      len(matched),
		HasMore:      end < len(matched),
	}

	for _, source := range matched[start:end] {
		result.Transactions = append(result.Transactions, newTransaction(source))
	}

	return result, nil
}
