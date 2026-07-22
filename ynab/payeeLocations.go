package ynab

import (
	"context"
	"fmt"
	"net/http"
)

type PayeeLocationsService struct {
	client *client
}

// Returns all payee locations. https://api.ynab.com/v1#/Payee_Locations/getPayeeLocations
func (s *PayeeLocationsService) List(
	ctx context.Context,
	budgetID BudgetID,
) (PayeeLocationsResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/payee_locations", budgetID),
		http.NoBody,
	)
	if err != nil {
		return PayeeLocationsResponse{}, err
	}

	target := PayeeLocationsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return PayeeLocationsResponse{}, err
	}

	return target, nil
}

// Returns a single payee location. https://api.ynab.com/v1#/Payee_Locations/getPayeeLocationById
func (s *PayeeLocationsService) Get(
	ctx context.Context,
	budgetID BudgetID,
	payeeLocationID PayeeLocationID,
) (PayeeLocationResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/payee_locations/%s", budgetID, payeeLocationID),
		http.NoBody,
	)
	if err != nil {
		return PayeeLocationResponse{}, err
	}

	target := PayeeLocationResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return PayeeLocationResponse{}, err
	}

	return target, nil
}

// Returns all payee locations for a specified payee. https://api.ynab.com/v1#/Payee_Locations/getPayeeLocationsByPayee
func (s *PayeeLocationsService) ListByPayee(
	ctx context.Context,
	budgetID BudgetID,
	payeeID PayeeID,
) (PayeeLocationsResponse, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		fmt.Sprintf("/budgets/%s/payees/%s/payee_locations", budgetID, payeeID),
		http.NoBody,
	)
	if err != nil {
		return PayeeLocationsResponse{}, err
	}

	target := PayeeLocationsResponse{}

	if err := s.client.Do(request, &target); err != nil {
		return PayeeLocationsResponse{}, err
	}

	return target, nil
}
