package ynab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type ScheduledTransactionsService struct {
	client *client
}

// Returns all scheduled transactions. https://api.ynab.com/v1#/Scheduled_Transactions/getScheduledTransactions
func (s *ScheduledTransactionsService) List(
	ctx context.Context,
	budgetID BudgetID,
	lastKnowledgeOfServer *int64,
) (ScheduledTransactionsResponse, error) {
	path := fmt.Sprintf("/budgets/%s/scheduled_transactions", budgetID)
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
		return ScheduledTransactionsResponse{}, err
	}

	target := ScheduledTransactionsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return ScheduledTransactionsResponse{}, err
	}

	return target, nil
}

// Returns a single scheduled transaction. https://api.ynab.com/v1#/Scheduled_Transactions/getScheduledTransactionById
func (s *ScheduledTransactionsService) Get(
	ctx context.Context,
	budgetID BudgetID,
	scheduledTransactionID ScheduledTransactionID,
) (ScheduledTransactionResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/scheduled_transactions/%s", budgetID, scheduledTransactionID),
		http.NoBody,
	)
	if err != nil {
		return ScheduledTransactionResponse{}, err
	}

	target := ScheduledTransactionResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return ScheduledTransactionResponse{}, err
	}

	return target, nil
}

// Creates a single scheduled transaction. https://api.ynab.com/v1#/Scheduled_Transactions/createScheduledTransaction
func (s *ScheduledTransactionsService) Create(
	ctx context.Context,
	budgetID BudgetID,
	scheduledTransaction SaveScheduledTransaction,
) (ScheduledTransactionResponse, error) {
	payloadBytes, err := json.Marshal(PostScheduledTransactionWrapper{
		ScheduledTransaction: scheduledTransaction,
	})
	if err != nil {
		return ScheduledTransactionResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		fmt.Sprintf("/budgets/%s/scheduled_transactions", budgetID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return ScheduledTransactionResponse{}, err
	}

	target := ScheduledTransactionResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return ScheduledTransactionResponse{}, err
	}

	return target, nil
}

// Updates a single scheduled transaction. https://api.ynab.com/v1#/Scheduled_Transactions/updateScheduledTransaction
func (s *ScheduledTransactionsService) Update(
	ctx context.Context,
	budgetID BudgetID,
	scheduledTransactionID ScheduledTransactionID,
	scheduledTransaction SaveScheduledTransaction,
) (ScheduledTransactionResponse, error) {
	payloadBytes, err := json.Marshal(PutScheduledTransactionWrapper{
		ScheduledTransaction: scheduledTransaction,
	})
	if err != nil {
		return ScheduledTransactionResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPut,
		fmt.Sprintf("/budgets/%s/scheduled_transactions/%s", budgetID, scheduledTransactionID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return ScheduledTransactionResponse{}, err
	}

	target := ScheduledTransactionResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return ScheduledTransactionResponse{}, err
	}

	return target, nil
}

// Deletes a single scheduled transaction. https://api.ynab.com/v1#/Scheduled_Transactions/deleteScheduledTransaction
func (s *ScheduledTransactionsService) Delete(
	ctx context.Context,
	budgetID BudgetID,
	scheduledTransactionID ScheduledTransactionID,
) (ScheduledTransactionResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodDelete,
		fmt.Sprintf("/budgets/%s/scheduled_transactions/%s", budgetID, scheduledTransactionID),
		http.NoBody,
	)
	if err != nil {
		return ScheduledTransactionResponse{}, err
	}

	target := ScheduledTransactionResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return ScheduledTransactionResponse{}, err
	}

	return target, nil
}
