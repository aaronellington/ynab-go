package ynab_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aaronellington/ynab-go/ynab"
)

func respondWith(statusCode int, body string, inspect func(*http.Request)) ynab.ConfigFunc {
	return ynab.SetRoundTripper(MockRoundTripper{
		RoundTripFunc: func(r *http.Request) (*http.Response, error) {
			if inspect != nil {
				inspect(r)
			}

			return &http.Response{
				StatusCode: statusCode,
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		},
	})
}

func TestLastKnowledgeOfServerIsSentByValue(t *testing.T) {
	knowledge := int64(42)

	calls := map[string]func(*ynab.Service) error{
		"budget": func(y *ynab.Service) error {
			_, err := y.Budgets().Get(context.Background(), "b1", &knowledge)

			return err
		},
		"accounts": func(y *ynab.Service) error {
			_, err := y.Accounts().List(context.Background(), "b1", &knowledge)

			return err
		},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			actual := ""
			y := ynab.New("token", respondWith(http.StatusOK, `{}`, func(r *http.Request) {
				actual = r.URL.Query().Get("last_knowledge_of_server")
			}))

			if err := call(y); err != nil {
				t.Fatal(err)
			}

			if actual != "42" {
				t.Fatalf("expected 42, got %q", actual)
			}
		})
	}
}

func TestAccountCreatePayload(t *testing.T) {
	payload := map[string]map[string]any{}

	y := ynab.New("token", respondWith(http.StatusCreated, `{}`, func(r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
	}))

	if _, err := y.Accounts().Create(context.Background(), "b1", ynab.SaveAccount{
		Name:    "Cash",
		Type:    ynab.AccountTypeCash,
		Balance: 1500,
	}); err != nil {
		t.Fatal(err)
	}

	if payload["account"]["balance"] != float64(1500) {
		t.Fatalf("wrong payload: %v", payload)
	}
}

func TestNonJSONErrorKeepsStatus(t *testing.T) {
	for _, body := range []string{"<html>Bad Gateway</html>", "", "{}"} {
		y := ynab.New("token", respondWith(http.StatusBadGateway, body, nil))

		_, err := y.User().Get(context.Background())

		ynabErr := ynab.ErrorResponse{}
		if !errors.As(err, &ynabErr) {
			t.Fatalf("expected an ErrorResponse, got %v", err)
		}

		if ynabErr.ErrorDetail.ID != "502" || ynabErr.HTTPResponse.StatusCode != http.StatusBadGateway {
			t.Fatalf("wrong error: %+v", ynabErr)
		}
	}
}
