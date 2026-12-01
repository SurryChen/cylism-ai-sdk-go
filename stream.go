package cylismai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Event carries a durable run event. An output.delta event includes the
// incremental text in the delta property of Data.
type Event struct {
	Seq       int64           `json:"seq"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}

// RunAndWait starts a run and waits for its final snapshot or approval pause.
// If waiting fails after submission, the returned Run still carries its ID.
func (c *Client) RunAndWait(ctx context.Context, key string, input RunInput) (Run, error) {
	run, err := c.StartRun(ctx, key, input)
	if err != nil {
		return run, err
	}
	final, err := c.WatchRun(ctx, run.ID, 0, nil)
	if err != nil {
		return run, err
	}
	return final, nil
}

// WatchRun reads events after afterSeq and returns the final snapshot or the
// waiting_approval snapshot. Each event advances the cursor after the handler
// succeeds. An interrupted body may reconnect up to three times. A nil handler
// waits for the snapshot. Cancel the context to close the local subscription.
func (c *Client) WatchRun(ctx context.Context, id string, afterSeq int64, handle func(Event) error) (Run, error) {
	path, err := runPath(id)
	if err != nil {
		return Run{}, err
	}
	if afterSeq < 0 {
		return Run{}, errors.New("cylism ai: event cursor cannot be negative")
	}
	for attempt := 0; ; attempt++ {
		eventPath := path + "/events?after_seq=" + strconv.FormatInt(afterSeq, 10)
		resp, err := c.request(ctx, http.MethodGet, eventPath, "", nil, http.StatusOK, "text/event-stream")
		if err != nil {
			return Run{}, err
		}
		contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if contentType != "text/event-stream" {
			resp.Body.Close()
			return Run{}, errors.New("cylism ai: expected an event stream")
		}
		run, interrupted, err := readEvents(resp.Body, &afterSeq, handle)
		resp.Body.Close()
		if !interrupted || attempt == 3 {
			return run, err
		}
		select {
		case <-ctx.Done():
			return Run{}, ctx.Err()
		case <-time.After(time.Duration(1<<attempt) * 100 * time.Millisecond):
		}
	}
}

func readEvents(reader io.Reader, cursor *int64, handle func(Event) error) (Run, bool, error) {
	const maxEventSize = 16 << 20
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), maxEventSize)
	var frame strings.Builder
	var kind string
	first := true
	for scanner.Scan() {
		line := scanner.Text()
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		if line != "" {
			name, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch name {
			case "event":
				kind = value
			case "data":
				if frame.Len()+len(value)+1 > maxEventSize {
					return Run{}, false, errors.New("cylism ai: event exceeds size limit")
				}
				frame.WriteString(value)
				frame.WriteByte('\n')
			}
			continue
		}
		if frame.Len() == 0 {
			kind = ""
			continue
		}
		data := []byte(strings.TrimSuffix(frame.String(), "\n"))
		frame.Reset()
		switch kind {
		case "run.finished":
			var run Run
			if err := json.Unmarshal(data, &run); err != nil {
				return Run{}, false, fmt.Errorf("cylism ai: decode final snapshot: %w", err)
			}
			if run.ID == "" || run.Status == "" {
				return Run{}, false, errors.New("cylism ai: missing run ID or status in final snapshot")
			}
			return run, false, nil
		case "stream.error":
			var failure Failure
			if err := json.Unmarshal(data, &failure); err != nil {
				return Run{}, false, fmt.Errorf("cylism ai: decode stream error: %w", err)
			}
			return Run{}, false, &failure
		default:
			var event Event
			if err := json.Unmarshal(data, &event); err != nil {
				return Run{}, false, fmt.Errorf("cylism ai: decode run event: %w", err)
			}
			if event.Seq <= 0 {
				return Run{}, false, errors.New("cylism ai: invalid event sequence")
			}
			if event.Seq > *cursor {
				if handle != nil {
					if err := handle(event); err != nil {
						return Run{}, false, err
					}
				}
				*cursor = event.Seq
			}
		}
		kind = ""
	}
	if err := scanner.Err(); err != nil {
		var networkError net.Error
		return Run{}, errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &networkError), err
	}
	return Run{}, true, io.ErrUnexpectedEOF
}
