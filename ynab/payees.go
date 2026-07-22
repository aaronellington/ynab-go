package ynab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type PayeesService struct {
	client *client
}

// Returns all payees. https://api.ynab.com/v1#/Payees/getPayees
func (s *PayeesService) List(
	ctx context.Context,
	budgetID BudgetID,
	lastKnowledgeOfServer *int64,
) (PayeesResponse, error) {
	path := fmt.Sprintf("/budgets/%s/payees", budgetID)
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
		return PayeesResponse{}, err
	}

	target := PayeesResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return PayeesResponse{}, err
	}

	return target, nil
}

// Returns a single payee. https://api.ynab.com/v1#/Payees/getPayeeById
func (s *PayeesService) Get(
	ctx context.Context,
	budgetID BudgetID,
	payeeID PayeeID,
) (PayeeResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/payees/%s", budgetID, payeeID),
		http.NoBody,
	)
	if err != nil {
		return PayeeResponse{}, err
	}

	target := PayeeResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return PayeeResponse{}, err
	}

	return target, nil
}

// Updates a payee. https://api.ynab.com/v1#/Payees/updatePayee
func (s *PayeesService) Update(
	ctx context.Context,
	budgetID BudgetID,
	payeeID PayeeID,
	payee SavePayee,
) (SavePayeeResponse, error) {
	payloadBytes, err := json.Marshal(PatchPayeeWrapper{
		Payee: payee,
	})
	if err != nil {
		return SavePayeeResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/budgets/%s/payees/%s", budgetID, payeeID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return SavePayeeResponse{}, err
	}

	target := SavePayeeResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return SavePayeeResponse{}, err
	}

	return target, nil
}
