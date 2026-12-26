package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"acorn/internal/domain"
)

// OpenRouterReader reads the key's limit and the account's credits.
type OpenRouterReader struct {
	BaseURL string // default https://openrouter.ai/api/v1
	Key     string
	Client  *http.Client
}

// Read implements Source.Read.
func (o *OpenRouterReader) Read(ctx context.Context) (Limits, error) {
	base := strings.TrimRight(o.BaseURL, "/")
	if base == "" {
		base = "https://openrouter.ai/api/v1"
	}
	get := func(path string, v any) (int, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", base+path, nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+o.Key)
		req.Header.Set("Accept", "application/json")
		body, status, err := doGet(o.Client, req)
		if err != nil || status != 200 {
			return status, err
		}
		return status, json.Unmarshal(body, v)
	}
	var key struct {
		Data struct {
			Usage          *float64 `json:"usage"`
			Limit          *float64 `json:"limit"`
			LimitRemaining *float64 `json:"limit_remaining"`
			IsFreeTier     bool     `json:"is_free_tier"`
		} `json:"data"`
	}
	status, err := get("/key", &key)
	if err != nil {
		return Limits{}, &ReadError{Msg: "Could not reach OpenRouter to read the balance.", HintText: "Check the server's internet connection.", Cause: err}
	}
	if status == 401 || status == 403 {
		return Limits{}, &ReadError{Msg: "OpenRouter did not accept the API key.", HintText: "Check the key in Settings › Brains.", Cause: fmt.Errorf("status %d", status)}
	}
	if status != 200 {
		return Limits{}, &ReadError{Msg: "OpenRouter could not report the balance right now.", HintText: "Try again in a few minutes.", Cause: fmt.Errorf("status %d", status)}
	}
	l := Limits{Status: "ok"}
	if key.Data.IsFreeTier {
		l.Plan = domain.Ptr("Free")
	}
	var credits struct {
		Data struct {
			TotalCredits *float64 `json:"total_credits"`
			TotalUsage   *float64 `json:"total_usage"`
		} `json:"data"`
	}
	if st, err := get("/credits", &credits); err == nil && st == 200 && credits.Data.TotalCredits != nil && credits.Data.TotalUsage != nil {
		left := *credits.Data.TotalCredits - *credits.Data.TotalUsage
		l.Balances = append(l.Balances, Balance{Currency: "USD", Remaining: &left, Used: credits.Data.TotalUsage,
			Limit: credits.Data.TotalCredits, Label: "Account credits"})
	}
	if key.Data.Limit != nil {
		l.Balances = append(l.Balances, Balance{Currency: "USD", Remaining: key.Data.LimitRemaining, Limit: key.Data.Limit,
			Used: key.Data.Usage, Label: "Key limit"})
	} else if len(l.Balances) == 0 && key.Data.Usage != nil {
		l.Balances = append(l.Balances, Balance{Currency: "USD", Used: key.Data.Usage, Label: "Spent with this key"})
	}
	return l, nil
}
