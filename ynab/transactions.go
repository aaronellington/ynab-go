package ynab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type TransactionsService struct {
	client *client
}

// Returns budget transactions. https://api.ynab.com/v1#/Transactions/getTransactions
func (s *TransactionsService) List(
	ctx context.Context,
	budgetID BudgetID,
	lastKnowledgeOfServer *int64,
) (TransactionsResponse, error) {
	path := fmt.Sprintf("/budgets/%s/transactions", budgetID)
	if lastKnowledgeOfServer != nil {
		path = fmt.Sprintf(
			"%s?last_knowledge_of_server=%d",
			path,
			*lastKnowledgeOfServer,
		)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		path,
		http.NoBody,
	)
	if err != nil {
		return TransactionsResponse{}, err
	}

	target := TransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return TransactionsResponse{}, err
	}

	return target, nil
}

// Returns a single transaction. https://api.ynab.com/v1#/Transactions/getTransactionById
func (s *TransactionsService) Get(
	ctx context.Context,
	budgetID BudgetID,
	transactionID TransactionID,
) (TransactionResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/transactions/%s", budgetID, transactionID),
		http.NoBody,
	)
	if err != nil {
		return TransactionResponse{}, err
	}

	target := TransactionResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return TransactionResponse{}, err
	}

	return target, nil
}

// Creates a single transaction. https://api.ynab.com/v1#/Transactions/createTransaction
func (s *TransactionsService) Create(
	ctx context.Context,
	budgetID BudgetID,
	transaction SaveTransaction,
) (SaveTransactionsResponse, error) {
	return s.create(ctx, budgetID, PostTransactionsWrapper{
		Transaction: &transaction,
	})
}

// Creates multiple transactions. https://api.ynab.com/v1#/Transactions/createTransaction
func (s *TransactionsService) CreateMultiple(
	ctx context.Context,
	budgetID BudgetID,
	transactions []SaveTransaction,
) (SaveTransactionsResponse, error) {
	return s.create(ctx, budgetID, PostTransactionsWrapper{
		Transactions: transactions,
	})
}

func (s *TransactionsService) create(
	ctx context.Context,
	budgetID BudgetID,
	wrapper PostTransactionsWrapper,
) (SaveTransactionsResponse, error) {
	payloadBytes, err := json.Marshal(wrapper)
	if err != nil {
		return SaveTransactionsResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		fmt.Sprintf("/budgets/%s/transactions", budgetID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return SaveTransactionsResponse{}, err
	}

	target := SaveTransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return SaveTransactionsResponse{}, err
	}

	return target, nil
}

// Updates a single transaction. https://api.ynab.com/v1#/Transactions/updateTransaction
func (s *TransactionsService) Update(
	ctx context.Context,
	budgetID BudgetID,
	transactionID TransactionID,
	transaction SaveTransaction,
) (TransactionResponse, error) {
	payloadBytes, err := json.Marshal(PutTransactionWrapper{
		Transaction: transaction,
	})
	if err != nil {
		return TransactionResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPut,
		fmt.Sprintf("/budgets/%s/transactions/%s", budgetID, transactionID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return TransactionResponse{}, err
	}

	target := TransactionResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return TransactionResponse{}, err
	}

	return target, nil
}

// Updates multiple transactions, by id or import_id. https://api.ynab.com/v1#/Transactions/updateTransactions
func (s *TransactionsService) UpdateMultiple(
	ctx context.Context,
	budgetID BudgetID,
	transactions []SaveTransactionWithID,
) (SaveTransactionsResponse, error) {
	payloadBytes, err := json.Marshal(PatchTransactionsWrapper{
		Transactions: transactions,
	})
	if err != nil {
		return SaveTransactionsResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/budgets/%s/transactions", budgetID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return SaveTransactionsResponse{}, err
	}

	target := SaveTransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return SaveTransactionsResponse{}, err
	}

	return target, nil
}

// Deletes a single transaction. https://api.ynab.com/v1#/Transactions/deleteTransaction
func (s *TransactionsService) Delete(
	ctx context.Context,
	budgetID BudgetID,
	transactionID TransactionID,
) (TransactionResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodDelete,
		fmt.Sprintf("/budgets/%s/transactions/%s", budgetID, transactionID),
		http.NoBody,
	)
	if err != nil {
		return TransactionResponse{}, err
	}

	target := TransactionResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return TransactionResponse{}, err
	}

	return target, nil
}

// Imports available transactions on all linked accounts for the budget. https://api.ynab.com/v1#/Transactions/importTransactions
func (s *TransactionsService) Import(
	ctx context.Context,
	budgetID BudgetID,
) (TransactionsImportResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		fmt.Sprintf("/budgets/%s/transactions/import", budgetID),
		http.NoBody,
	)
	if err != nil {
		return TransactionsImportResponse{}, err
	}

	target := TransactionsImportResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return TransactionsImportResponse{}, err
	}

	return target, nil
}

// Returns all transactions for a specified account. https://api.ynab.com/v1#/Transactions/getTransactionsByAccount
func (s *TransactionsService) ListByAccount(
	ctx context.Context,
	budgetID BudgetID,
	accountID AccountID,
	lastKnowledgeOfServer *int64,
) (TransactionsResponse, error) {
	path := fmt.Sprintf("/budgets/%s/accounts/%s/transactions", budgetID, accountID)
	if lastKnowledgeOfServer != nil {
		path = fmt.Sprintf(
			"%s?last_knowledge_of_server=%d",
			path,
			*lastKnowledgeOfServer,
		)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		path,
		http.NoBody,
	)
	if err != nil {
		return TransactionsResponse{}, err
	}

	target := TransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return TransactionsResponse{}, err
	}

	return target, nil
}

// Returns all transactions for a specified category. https://api.ynab.com/v1#/Transactions/getTransactionsByCategory
func (s *TransactionsService) ListByCategory(
	ctx context.Context,
	budgetID BudgetID,
	categoryID CategoryID,
	lastKnowledgeOfServer *int64,
) (HybridTransactionsResponse, error) {
	path := fmt.Sprintf("/budgets/%s/categories/%s/transactions", budgetID, categoryID)
	if lastKnowledgeOfServer != nil {
		path = fmt.Sprintf(
			"%s?last_knowledge_of_server=%d",
			path,
			*lastKnowledgeOfServer,
		)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		path,
		http.NoBody,
	)
	if err != nil {
		return HybridTransactionsResponse{}, err
	}

	target := HybridTransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return HybridTransactionsResponse{}, err
	}

	return target, nil
}

// Returns all transactions for a specified payee. https://api.ynab.com/v1#/Transactions/getTransactionsByPayee
func (s *TransactionsService) ListByPayee(
	ctx context.Context,
	budgetID BudgetID,
	payeeID PayeeID,
	lastKnowledgeOfServer *int64,
) (HybridTransactionsResponse, error) {
	path := fmt.Sprintf("/budgets/%s/payees/%s/transactions", budgetID, payeeID)
	if lastKnowledgeOfServer != nil {
		path = fmt.Sprintf(
			"%s?last_knowledge_of_server=%d",
			path,
			*lastKnowledgeOfServer,
		)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		path,
		http.NoBody,
	)
	if err != nil {
		return HybridTransactionsResponse{}, err
	}

	target := HybridTransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return HybridTransactionsResponse{}, err
	}

	return target, nil
}

// Returns all transactions for a specified month. The month parameter may be
// "current" or an ISO formatted date such as "2024-01-01".
// https://api.ynab.com/v1#/Transactions/getTransactionsByMonth
func (s *TransactionsService) ListByMonth(
	ctx context.Context,
	budgetID BudgetID,
	month string,
	lastKnowledgeOfServer *int64,
) (TransactionsResponse, error) {
	path := fmt.Sprintf("/budgets/%s/months/%s/transactions", budgetID, month)
	if lastKnowledgeOfServer != nil {
		path = fmt.Sprintf(
			"%s?last_knowledge_of_server=%d",
			path,
			*lastKnowledgeOfServer,
		)
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		path,
		http.NoBody,
	)
	if err != nil {
		return TransactionsResponse{}, err
	}

	target := TransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return TransactionsResponse{}, err
	}

	return target, nil
}
