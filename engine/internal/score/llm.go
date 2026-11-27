package score

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// LLMClient is a minimal OpenAI-compatible chat-completions client used for
// the optional LLM triage pass (PRD §7.10). It is fully OFF unless an endpoint
// is configured.
type LLMClient struct {
	endpoint string
	model    string
	apiKey   string
	http     *http.Client
}

// NewLLMClient returns a client, or nil when endpoint is empty (feature off).
func NewLLMClient(endpoint, model, apiKey string) *LLMClient {
	if strings.TrimSpace(endpoint) == "" {
		return nil
	}
	if strings.TrimSpace(model) == "" {
		model = "gpt-4o-mini"
	}
	return &LLMClient{
		endpoint: strings.TrimSpace(endpoint),
		model:    model,
		apiKey:   apiKey,
		http:     &http.Client{Timeout: 20 * time.Second},
	}
}

// LLMResult is the triage verdict the model is asked to return.
type LLMResult struct {
	Impersonates bool    `json:"impersonates"`
	Confidence   float64 `json:"confidence"`
	Reason       string  `json:"reason"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Triage asks the model whether the candidate page impersonates the brand and
// returns the parsed verdict. The caller records the verdict as "content"
// evidence; a nil result means the model did not produce a usable answer.
func (c *LLMClient) Triage(ctx context.Context, brandName, domain, title string) (*LLMResult, error) {
	if c == nil {
		return nil, nil
	}
	prompt := fmt.Sprintf(
		"Is the page at domain %q (title %q) impersonating the brand %q? Answer only JSON: {\"impersonates\": bool, \"confidence\": float 0-1, \"reason\": string}",
		domain, title, brandName,
	)
	body, err := json.Marshal(chatRequest{
		Model: c.model,
		Messages: []chatMessage{
			{Role: "system", Content: "You triage suspected brand-impersonation pages. Answer with only a JSON object."},
			{Role: "user", Content: prompt},
		},
		Temperature: 0,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("llm: status %d", resp.StatusCode)
	}

	var out chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if len(out.Choices) == 0 {
		return nil, fmt.Errorf("llm: empty response")
	}
	content := stripFences(out.Choices[0].Message.Content)

	var res LLMResult
	if err := json.Unmarshal([]byte(content), &res); err != nil {
		return nil, fmt.Errorf("llm: parse verdict: %w", err)
	}
	return &res, nil
}

// stripFences removes a markdown code fence if the model wrapped its JSON.
func stripFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```")
		if i := strings.Index(s, "json"); i == 0 {
			s = strings.TrimPrefix(s, "json")
		}
		s = strings.TrimSuffix(s, "```")
		s = strings.TrimSpace(s)
	}
	return s
}
