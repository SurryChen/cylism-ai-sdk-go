package cylismai_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	ai "github.com/SurryChen/cylism-ai-sdk-go"
)

func TestRunAndWaitResumesEvents(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/ai/v1/runs", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Target struct {
				ID      string `json:"id"`
				Version int    `json:"version"`
			} `json:"target"`
			Input   map[string]string `json:"input"`
			Stream  bool              `json:"stream"`
			EndUser string            `json:"end_user"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || input.Target.ID != "summary" ||
			input.Target.Version != 1 || input.Input["input"] != "example" ||
			r.Header.Get("Idempotency-Key") != "ticket-42" {
			t.Error("invalid submission", err, input)
		}
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, `{"id":"run-1","status":"queued"}`)
	})
	mux.HandleFunc("GET /api/ai/v1/runs/run-1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		switch r.URL.Query().Get("after_seq") {
		case "0":
			io.WriteString(w, ": heartbeat\r\n\r\nid: 1\r\nevent: output.delta\r\n"+
				"data: {\"seq\":1,\"type\":\"output.delta\",\r\ndata: \"data\":{\"delta\":\"hi\"}}\r\n\r\n")
		case "1":
			io.WriteString(w, "id: 1\nevent: output.delta\ndata: {\"seq\":1,\"type\":\"output.delta\"}\n\n"+
				"id: 2\nevent: output.delta\ndata: {\"seq\":2,\"type\":\"output.delta\"}\n\n"+
				"event: run.finished\ndata: {\"id\":\"run-1\",\"status\":\"succeeded\",\"result\":{\"text\":\"hi\"}}\n\n")
		default:
			t.Error("unexpected event cursor", r.URL.RawQuery)
		}
	})
	mux.HandleFunc("GET /api/ai/v1/runs/run-1", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"id":"run-1","status":"waiting_approval"}`)
	})
	mux.HandleFunc("POST /api/ai/v1/runs/run-1/cancel", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("GET /api/ai/v1/runs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"code":"application_limit","request_id":"request-1"}}`)
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("missing application credential")
		}
		mux.ServeHTTP(w, r)
	}))
	defer server.Close()
	client, err := ai.New(ai.Config{BaseURL: server.URL, APIKey: "fixture-key"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	input := ai.RunInput{Target: ai.Target{ID: "summary", Version: 1}, Input: map[string]string{"input": "example"}}
	run, err := client.RunAndWait(ctx, "ticket-42", input)
	if err != nil || run.Status != "succeeded" || run.Result == nil || run.Result.Text != "hi" {
		t.Fatalf("unexpected run: %+v, %v", run, err)
	}
	var events []int64
	_, err = client.WatchRun(ctx, run.ID, 0, func(event ai.Event) error {
		events = append(events, event.Seq)
		return nil
	})
	if err != nil || !reflect.DeepEqual(events, []int64{1, 2}) {
		t.Fatalf("event sequences %v, %v", events, err)
	}
	stopped := errors.New("consumer stopped")
	_, err = client.WatchRun(ctx, run.ID, 0, func(ai.Event) error { return stopped })
	if !errors.Is(err, stopped) {
		t.Fatalf("handler failure should stop watching: %v", err)
	}
	snapshot, err := client.GetRun(ctx, run.ID)
	if err != nil || snapshot.Status != "waiting_approval" {
		t.Fatalf("unexpected run snapshot: %+v, %v", snapshot, err)
	}
	if err := client.CancelRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	_, err = client.ListRuns(ctx)
	var apiError *ai.APIError
	if !errors.As(err, &apiError) || apiError.Code != "application_limit" ||
		apiError.RequestID != "request-1" || apiError.RetryAfter != "60" || apiError.StatusCode != 429 {
		t.Fatalf("unexpected API error: %v", err)
	}
}
