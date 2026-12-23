//go:build plugin

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
)

var validSession = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

type request struct {
	ID     string            `json:"id"`
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args"`
}
type response struct {
	ID    string `json:"id"`
	Value any    `json:"value"`
	Error string `json:"error,omitempty"`
}

func dispatch(ctx context.Context, t *Tracker, r request) (any, error) {
	arg := func(i int, v any) error {
		if i >= len(r.Args) || string(r.Args[i]) == "null" {
			return errors.New("missing argument")
		}
		return json.Unmarshal(r.Args[i], v)
	}
	var a, b string
	var f Filter
	var p Preferences
	switch r.Method {
	case "$hello":
		if len(r.Args) == 0 {
			return map[string]any{"protocol": 2, "id": "skill-stats"}, nil
		}
	case "OwnedBinding":
		if len(r.Args) == 0 {
			return t.OwnedBinding()
		}
	case "BindOwnedRepository":
		if len(r.Args) == 1 && arg(0, &a) == nil {
			return t.BindOwnedRepository(a)
		}
	case "RefreshOwnedRepository":
		if len(r.Args) == 0 {
			return t.RefreshOwnedRepository()
		}
	case "Inventory":
		if len(r.Args) == 0 || len(r.Args) == 1 && arg(0, &a) == nil {
			return t.inventoryWithContext(ctx, a), nil
		}
	case "SecurityAudit":
		if len(r.Args) == 0 || len(r.Args) == 1 && arg(0, &a) == nil {
			return t.securityAuditWithContext(ctx, a), nil
		}
	case "InventoryPreview":
		if len(r.Args) == 1 && arg(0, &a) == nil {
			return t.InventoryPreview(a), nil
		}
	case "InventoryDiff":
		if len(r.Args) == 2 && arg(0, &a) == nil && arg(1, &b) == nil {
			return t.InventoryDiff(a, b), nil
		}
	case "LoadSettings":
		if len(r.Args) == 0 {
			return t.LoadSettings("", "")
		}
		if len(r.Args) == 2 && arg(0, &a) == nil && arg(1, &b) == nil {
			return t.LoadSettings(a, b)
		}
	case "Scan":
		if (len(r.Args) == 2 || len(r.Args) == 3) && arg(0, &a) == nil && arg(1, &b) == nil {
			var c string
			if len(r.Args) == 3 && arg(2, &c) != nil {
				break
			}
			return t.scan(ctx, a, b, c), nil
		}
	case "SaveSettings":
		if len(r.Args) == 1 && arg(0, &p) == nil {
			return nil, t.SaveSettings(p)
		}
	case "GetStats":
		if len(r.Args) == 1 && arg(0, &f) == nil {
			return t.GetStats(f), nil
		}
	case "ResolveSession":
		var index int
		if len(r.Args) == 3 && arg(0, &f) == nil && arg(1, &a) == nil && arg(2, &index) == nil {
			rows := t.GetHistory(f, a)
			if index >= 0 && index < len(rows) && validSession.MatchString(rows[index].session) {
				return rows[index].session, nil
			}
		}
	case "Preview":
		if len(r.Args) == 2 && arg(0, &f) == nil && arg(1, &a) == nil {
			return t.Preview(f, a), nil
		}
	case "GetHistory":
		if len(r.Args) == 2 && arg(0, &f) == nil && arg(1, &a) == nil {
			return t.GetHistory(f, a), nil
		}
	}
	return nil, errors.New("invalid request")
}

func reply(ctx context.Context, t *Tracker, r request) response {
	v, err := dispatch(ctx, t, r)
	resp := response{ID: r.ID, Value: v}
	if err != nil {
		resp.Error = err.Error()
	}
	return resp
}

func main() { serve(newTracker(), os.Stdin, os.Stdout) }

func serve(t *Tracker, input io.Reader, output io.Writer) {
	out := json.NewEncoder(output)
	requests := make(chan request)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(requests)
		in := bufio.NewScanner(input)
		in.Buffer(make([]byte, 64<<10), 4<<20)
		for in.Scan() {
			var r request
			if json.Unmarshal(in.Bytes(), &r) != nil || r.ID == "" {
				r = request{ID: r.ID}
			}
			select {
			case requests <- r:
			case <-stop:
				return
			}
		}
	}()

	// Ordinary calls are FIFO. Register cancellation before launching a scan:
	// even an immediately pipelined cancel applies only to this operation.
	var pending []request
	var active chan response
	var cancel context.CancelFunc
	var cancelMethod string
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()
	for requests != nil || active != nil || len(pending) > 0 {
		var r request
		if active == nil && len(pending) > 0 {
			r, pending = pending[0], pending[1:]
		} else {
			select {
			case resp := <-active:
				cancel()
				active, cancel, cancelMethod = nil, nil, ""
				if out.Encode(resp) != nil {
					return
				}
				continue
			case next, ok := <-requests:
				if !ok {
					requests = nil
					continue
				}
				r = next
			}
		}
		if (r.Method == "CancelInventory" || r.Method == "CancelScan") && len(r.Args) == 0 {
			matched := cancelMethod == r.Method
			if matched {
				cancel()
			}
			if out.Encode(response{ID: r.ID, Value: matched}) != nil {
				return
			}
			continue
		}
		if active != nil {
			pending = append(pending, r)
			continue
		}
		if r.Method == "Inventory" || r.Method == "Scan" {
			ctx, stopScan := context.WithCancel(context.Background())
			cancel, cancelMethod = stopScan, "Cancel"+r.Method
			active = make(chan response, 1)
			go func(done chan response) { done <- reply(ctx, t, r) }(active)
			continue
		}
		if out.Encode(reply(context.Background(), t, r)) != nil {
			return
		}
	}
}
