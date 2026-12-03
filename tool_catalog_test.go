package cylismai_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
)

func TestToolPublisherUsesDedicatedCatalogRoute(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/api/ai/v1/tool-sources/manager/catalog" ||
			r.Header.Get("Authorization") != "Bearer publisher-key" {
			t.Error("incorrect catalog request")
		}
		var body struct {
			Tools []ai.RegisteredTool `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
			len(body.Tools) != 1 || body.Tools[0].Name != "status" || body.Tools[0].Version != 1 {
			t.Errorf("incorrect manifest: %+v, %v", body, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	publisher, err := ai.NewToolPublisher(ai.ToolPublisherConfig{BaseURL: server.URL, Source: "manager", PublishKey: "publisher-key"})
	if err != nil {
		t.Fatal(err)
	}
	err = publisher.SyncTools(t.Context(), []ai.RegisteredTool{{
		Name: "status", Version: 1, Description: "Read status",
		InputSchema: json.RawMessage(`{"type":"object"}`), Access: "read", TimeoutSeconds: 5,
	}})
	if err != nil {
		t.Fatal(err)
	}
}
