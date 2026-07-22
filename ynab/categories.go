package ynab

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

type CategoriesService struct {
	client *client
}

// Returns all categories grouped by category group. https://api.ynab.com/v1#/Categories/getCategories
func (s *CategoriesService) List(
	ctx context.Context,
	budgetID BudgetID,
	lastKnowledgeOfServer *int64,
) (CategoriesResponse, error) {
	path := fmt.Sprintf("/budgets/%s/categories", budgetID)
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
		return CategoriesResponse{}, err
	}

	target := CategoriesResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return CategoriesResponse{}, err
	}

	return target, nil
}

// Returns a single category. https://api.ynab.com/v1#/Categories/getCategoryById
func (s *CategoriesService) Get(
	ctx context.Context,
	budgetID BudgetID,
	categoryID CategoryID,
) (CategoryResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/categories/%s", budgetID, categoryID),
		http.NoBody,
	)
	if err != nil {
		return CategoryResponse{}, err
	}

	target := CategoryResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return CategoryResponse{}, err
	}

	return target, nil
}

// Updates a category. https://api.ynab.com/v1#/Categories/updateCategory
func (s *CategoriesService) Update(
	ctx context.Context,
	budgetID BudgetID,
	categoryID CategoryID,
	category SaveCategory,
) (SaveCategoryResponse, error) {
	payloadBytes, err := json.Marshal(PatchCategoryWrapper{
		Category: category,
	})
	if err != nil {
		return SaveCategoryResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/budgets/%s/categories/%s", budgetID, categoryID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return SaveCategoryResponse{}, err
	}

	target := SaveCategoryResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return SaveCategoryResponse{}, err
	}

	return target, nil
}

// Returns a single category for a specific budget month. The month parameter
// may be "current" or an ISO formatted date such as "2024-01-01".
// https://api.ynab.com/v1#/Categories/getMonthCategoryById
func (s *CategoriesService) GetForMonth(
	ctx context.Context,
	budgetID BudgetID,
	month string,
	categoryID CategoryID,
) (CategoryResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/months/%s/categories/%s", budgetID, month, categoryID),
		http.NoBody,
	)
	if err != nil {
		return CategoryResponse{}, err
	}

	target := CategoryResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return CategoryResponse{}, err
	}

	return target, nil
}

// Updates a category for a specific budget month. The month parameter may be
// "current" or an ISO formatted date such as "2024-01-01".
// https://api.ynab.com/v1#/Categories/updateMonthCategory
func (s *CategoriesService) UpdateForMonth(
	ctx context.Context,
	budgetID BudgetID,
	month string,
	categoryID CategoryID,
	category SaveMonthCategory,
) (SaveCategoryResponse, error) {
	payloadBytes, err := json.Marshal(PatchMonthCategoryWrapper{
		Category: category,
	})
	if err != nil {
		return SaveCategoryResponse{}, err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPatch,
		fmt.Sprintf("/budgets/%s/months/%s/categories/%s", budgetID, month, categoryID),
		bytes.NewBuffer(payloadBytes),
	)
	if err != nil {
		return SaveCategoryResponse{}, err
	}

	target := SaveCategoryResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return SaveCategoryResponse{}, err
	}

	return target, nil
}
