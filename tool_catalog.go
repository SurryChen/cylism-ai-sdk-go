package cylismai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
)

var toolSourcePattern = regexp.MustCompile("^[a-z][a-z0-9_]{0,23}$")

// ToolPublisher synchronizes a service's tools with Cylism AI.
type ToolPublisher struct {
	client *Client
	path   string
}

// ToolPublisherConfig identifies an operator-provisioned source and its
// publishing credential. The service keeps its invocation credential separately.
type ToolPublisherConfig struct {
	BaseURL    string
	Source     string
	PublishKey string
	HTTPClient *http.Client
}

// RegisteredTool describes one immutable version. The AI operator enables new
// versions before they can be selected by an Agent.
type RegisteredTool struct {
	Name           string          `json:"name"`
	Version        int             `json:"version"`
	Description    string          `json:"description"`
	InputSchema    json.RawMessage `json:"input_schema"`
	OutputSchema   json.RawMessage `json:"output_schema,omitempty"`
	Access         string          `json:"access"`
	TimeoutSeconds int             `json:"timeout_seconds"`
}

func NewToolPublisher(cfg ToolPublisherConfig) (*ToolPublisher, error) {
	if !toolSourcePattern.MatchString(cfg.Source) {
		return nil, errors.New("cylism ai: invalid tool source")
	}
	client, err := New(Config{BaseURL: cfg.BaseURL, APIKey: cfg.PublishKey, HTTPClient: cfg.HTTPClient})
	if err != nil {
		return nil, err
	}
	return &ToolPublisher{client: client, path: "/tool-sources/" + cfg.Source + "/catalog"}, nil
}

// SyncTools registers versions in a single request. Repeated identical
// submissions succeed. A changed definition needs a new version.
func (p *ToolPublisher) SyncTools(ctx context.Context, tools []RegisteredTool) error {
	body := struct {
		Tools []RegisteredTool `json:"tools"`
	}{tools}
	return p.client.json(ctx, http.MethodPut, p.path, "", body, http.StatusNoContent, nil)
}
