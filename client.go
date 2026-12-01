// Package cylismai provides a server-side client for the Cylism AI application API.
package cylismai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Config holds the AI service origin and the key issued for the calling application.
type Config struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

// Client can be shared by concurrent requests.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// New constructs a client. Use a context deadline to bound each operation,
// including the time spent receiving events.
func New(config Config) (*Client, error) {
	base, err := url.Parse(config.BaseURL)
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") ||
		base.Hostname() == "" || base.User != nil || (base.Path != "" && base.Path != "/") ||
		base.ForceQuery || base.RawQuery != "" || strings.Contains(config.BaseURL, "#") {
		return nil, errors.New("cylism ai: BaseURL must be an HTTP or HTTPS origin")
	}
	if !visibleASCII(config.APIKey) {
		return nil, errors.New("cylism ai: invalid application API key")
	}
	client := &http.Client{}
	if config.HTTPClient != nil {
		*client = *config.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{baseURL: strings.TrimSuffix(base.String(), "/"), apiKey: config.APIKey, http: client}, nil
}

// Target identifies an AI capability or Agent. Version zero resolves the
// current production version, subject to the application's grants.
type Target struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

// RunTarget describes the target and version selected by the service.
type RunTarget struct {
	Target
	Kind string `json:"kind,omitempty"`
	Name string `json:"name,omitempty"`
}

// RunInput contains the input object defined by the target's schema.
type RunInput struct {
	Target  Target `json:"target"`
	Input   any    `json:"input"`
	Stream  bool   `json:"stream"`
	EndUser string `json:"end_user,omitempty"`
}

// Run is the public application-scoped snapshot returned by the service.
type Run struct {
	ID         string     `json:"id"`
	Status     string     `json:"status"`
	Target     RunTarget  `json:"target"`
	Result     *Result    `json:"result"`
	Error      *Failure   `json:"error"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Result holds the normalized output and model-reported usage.
type Result struct {
	ResponseID        string            `json:"response_id"`
	Model             string            `json:"model"`
	Status            string            `json:"status"`
	Text              string            `json:"text"`
	Output            []json.RawMessage `json:"output"`
	Usage             *Usage            `json:"usage"`
	UpstreamRequestID string            `json:"upstream_request_id,omitempty"`
	IncompleteDetails json.RawMessage   `json:"incomplete_details,omitempty"`
}

// Usage holds the provider's reported token counts and any available breakdown.
type Usage struct {
	InputTokens   int64           `json:"input_tokens"`
	OutputTokens  int64           `json:"output_tokens"`
	TotalTokens   int64           `json:"total_tokens"`
	InputDetails  json.RawMessage `json:"input_tokens_details,omitempty"`
	OutputDetails json.RawMessage `json:"output_tokens_details,omitempty"`
}

// Failure is an error reported by the platform, either for an HTTP request or a run.
type Failure struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

func (e *Failure) Error() string { return e.Message }

// APIError is a rejected HTTP request. Use errors.As and Code to handle a
// particular reason such as application_limit or application_cost_limit_exceeded.
type APIError struct {
	Failure
	StatusCode int
	RetryAfter string
}

func (e *APIError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("cylism ai: HTTP %d", e.StatusCode)
	}
	return fmt.Sprintf("cylism ai: HTTP %d (%s)", e.StatusCode, e.Code)
}

// StartRun submits a run. Reuse the same key and input when retrying a business request.
func (c *Client) StartRun(ctx context.Context, key string, input RunInput) (Run, error) {
	var run Run
	if len(key) > 200 || !visibleASCII(key) {
		return run, errors.New("cylism ai: idempotency key must contain 1 to 200 visible ASCII characters")
	}
	err := c.json(ctx, http.MethodPost, "/runs", key, input, http.StatusAccepted, &run)
	return run, err
}

// GetRun retrieves the current snapshot for a run owned by this application.
func (c *Client) GetRun(ctx context.Context, id string) (Run, error) {
	var run Run
	path, err := runPath(id)
	if err == nil {
		err = c.json(ctx, http.MethodGet, path, "", nil, http.StatusOK, &run)
	}
	return run, err
}

// RunList contains up to the 100 most recent runs and the total reported by the service.
type RunList struct {
	Items []Run `json:"items"`
	Total int64 `json:"total"`
}

// ListRuns lists recent runs for the calling application.
func (c *Client) ListRuns(ctx context.Context) (RunList, error) {
	var runs RunList
	err := c.json(ctx, http.MethodGet, "/runs", "", nil, http.StatusOK, &runs)
	return runs, err
}

// CancelRun requests cancellation. Use GetRun to check the resulting state.
func (c *Client) CancelRun(ctx context.Context, id string) error {
	path, err := runPath(id)
	if err != nil {
		return err
	}
	return c.json(ctx, http.MethodPost, path+"/cancel", "", nil, http.StatusAccepted, nil)
}

func visibleASCII(value string) bool {
	return value != "" && strings.IndexFunc(value, func(ch rune) bool { return ch < 0x21 || ch > 0x7e }) == -1
}

func runPath(id string) (string, error) {
	if id == "" || id == "." || id == ".." || strings.Contains(id, "/") {
		return "", errors.New("cylism ai: invalid run ID")
	}
	return "/runs/" + url.PathEscape(id), nil
}

func (c *Client) json(ctx context.Context, method, path, key string, input any, status int, output any) error {
	resp, err := c.request(ctx, method, path, key, input, status, "application/json")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if output == nil {
		return nil
	}
	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("cylism ai: decode response: %w", err)
	}
	return nil
}

func (c *Client) request(ctx context.Context, method, path, key string, input any, status int, accept string) (*http.Response, error) {
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return nil, fmt.Errorf("cylism ai: encode input: %w", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/api/ai/v1"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", accept)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == status {
		return resp, nil
	}
	defer resp.Body.Close()
	var envelope struct {
		Error Failure `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&envelope)
	return nil, &APIError{Failure: envelope.Error, StatusCode: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
}
