package ynab_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aaronellington/ynab-go/ynab"
)

// TestAccountsCreateSendsBalanceKey guards against a regression where
// SaveAccount.Balance serialized to the wrong JSON key.
func TestAccountsCreateSendsBalanceKey(t *testing.T) {
	ctx := context.Background()

	var capturedBody map[string]any

	y := ynab.New(
		"fake-access-token",
		ynab.SetRoundTripper(MockRoundTripper{
			RoundTripFunc: func(r *http.Request) (*http.Response, error) {
				bodyBytes, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}

				if err := json.Unmarshal(bodyBytes, &capturedBody); err != nil {
					return nil, err
				}

				return &http.Response{
					StatusCode: http.StatusCreated,
					Body:       io.NopCloser(strings.NewReader(`{"data":{"account":{}}}`)),
				}, nil
			},
		}),
	)

	_, err := y.Accounts().Create(ctx, "budget-id", ynab.SaveAccount{
		Name:    "Checking",
		Type:    ynab.AccountTypeChecking,
		Balance: 12345,
	})
	if err != nil {
		t.Fatal(err)
	}

	account, ok := capturedBody["account"].(map[string]any)
	if !ok {
		t.Fatalf("expected an account object in the request body, got %v", capturedBody)
	}

	balance, ok := account["balance"]
	if !ok {
		t.Fatalf("expected a \"balance\" key in the account body, got %v", account)
	}

	if balance != float64(12345) {
		t.Fatalf("wrong balance value sent. Found %v, expected %v", balance, 12345)
	}
}

// TestAccountsListSendsLastKnowledgeOfServer guards against a regression where
// the last_knowledge_of_server pointer was formatted as a memory address
// instead of its value.
func TestAccountsListSendsLastKnowledgeOfServer(t *testing.T) {
	ctx := context.Background()

	var capturedQuery string

	y := ynab.New(
		"fake-access-token",
		ynab.SetRoundTripper(MockRoundTripper{
			RoundTripFunc: func(r *http.Request) (*http.Response, error) {
				capturedQuery = r.URL.RawQuery

				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"data":{"accounts":[],"server_knowledge":0}}`)),
				}, nil
			},
		}),
	)

	lastKnowledgeOfServer := int64(42)

	if _, err := y.Accounts().List(ctx, "budget-id", &lastKnowledgeOfServer); err != nil {
		t.Fatal(err)
	}

	expected := "last_knowledge_of_server=42"
	if capturedQuery != expected {
		t.Fatalf("wrong query string sent. Found %q, expected %q", capturedQuery, expected)
	}
}
