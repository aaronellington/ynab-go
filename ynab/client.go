package ynab

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

type client struct {
	httpClient  *http.Client
	accessToken string
}

func (c *client) Do(request *http.Request, target any) error {
	request.Header.Add(
		"Authorization",
		fmt.Sprintf(
			"Bearer %s",
			c.accessToken,
		),
	)

	request.URL.Scheme = "https"
	request.URL.Host = "api.ynab.com"
	request.URL.Path = "/v1" + request.URL.Path

	response, err := c.httpClient.Do(request)
	if err != nil {
		return err
	}

	defer func() {
		_ = response.Body.Close()
	}()

	bodyBytes, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}

	if response.StatusCode >= http.StatusBadRequest {
		responseErr := ErrorResponse{
			HTTPResponse: response,
		}

		// Proxies and gateways can answer with a body that is not JSON. Keep the
		// status code available to the caller instead of a JSON syntax error.
		if err := json.Unmarshal(bodyBytes, &responseErr); err != nil || responseErr.ErrorDetail.ID == "" {
			responseErr.ErrorDetail = ErrorDetail{
				ID:     strconv.Itoa(response.StatusCode),
				Name:   "unexpected_response",
				Detail: http.StatusText(response.StatusCode),
			}
		}

		return responseErr
	}

	if target != nil {
		if err := json.Unmarshal(bodyBytes, target); err != nil {
			return err
		}
	}

	return nil
}
