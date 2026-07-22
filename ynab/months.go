package ynab

import (
	"context"
	"fmt"
	"net/http"
)

type MonthsService struct {
	client *client
}

// Returns all budget months. https://api.ynab.com/v1#/Months/getBudgetMonths
func (s *MonthsService) List(
	ctx context.Context,
	budgetID BudgetID,
	lastKnowledgeOfServer *int64,
) (MonthSummariesResponse, error) {
	path := fmt.Sprintf("/budgets/%s/months", budgetID)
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
		return MonthSummariesResponse{}, err
	}

	target := MonthSummariesResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return MonthSummariesResponse{}, err
	}

	return target, nil
}

// Returns a single budget month. The month parameter may be "current" or an
// ISO formatted date such as "2024-01-01".
// https://api.ynab.com/v1#/Months/getBudgetMonth
func (s *MonthsService) Get(
	ctx context.Context,
	budgetID BudgetID,
	month string,
) (MonthDetailResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/months/%s", budgetID, month),
		http.NoBody,
	)
	if err != nil {
		return MonthDetailResponse{}, err
	}

	target := MonthDetailResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return MonthDetailResponse{}, err
	}

	return target, nil
}
