//go:build plugin

package main

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"time"
)

var validSession = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

type request struct {
	ID     string
	Method string
	Args   []json.RawMessage
}
type response struct {
	ID    string
	Value any
	Error string
}

func dispatch(t *Tracker, r request) (any, error) {
	arg := func(i int, v any) error {
		if i >= len(r.Args) {
			return errors.New("missing argument")
		}
		return json.Unmarshal(r.Args[i], v)
	}
	var a, b string
	var f Filter
	var p Preferences
	switch r.Method {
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
			return t.Inventory(a), nil
		}
	case "InventoryPreview":
		if len(r.Args) == 1 && arg(0, &a) == nil {
			return t.InventoryPreview(a), nil
		}
	case "InventoryDiff":
		if len(r.Args) == 2 && arg(0, &a) == nil && arg(1, &b) == nil {
			return t.InventoryDiff(a, b), nil
		}
	case "CancelInventory":
		if len(r.Args) == 0 {
			return t.CancelInventory(), nil
		}
	case "Scan", "LoadSettings":
		if arg(0, &a) == nil && arg(1, &b) == nil {
			if r.Method == "Scan" {
				var c string
				if len(r.Args) > 2 && arg(2, &c) != nil {
					break
				}
				return t.Scan(a, b, c), nil
			}
			return t.LoadSettings(a, b)
		}
	case "SaveSettings":
		if arg(0, &p) == nil {
			return nil, t.SaveSettings(p)
		}
	case "GetStats":
		if arg(0, &f) == nil {
			return t.GetStats(f), nil
		}
	case "ResolveSession":
		var index int
		if arg(0, &f) == nil && arg(1, &a) == nil && arg(2, &index) == nil {
			rows := t.GetHistory(f, a)
			if index >= 0 && index < len(rows) && validSession.MatchString(rows[index].session) {
				return rows[index].session, nil
			}
		}
	case "Preview":
		if arg(0, &f) == nil && arg(1, &a) == nil {
			return t.Preview(f, a), nil
		}
	case "GetHistory":
		if arg(0, &f) == nil && arg(1, &a) == nil {
			return t.GetHistory(f, a), nil
		}
	}
	return nil, errors.New("invalid request")
}

func reply(t *Tracker, r request) response {
	v, err := dispatch(t, r)
	resp := response{ID: r.ID, Value: v}
	if err != nil {
		resp.Error = err.Error()
	}
	return resp
}

func main() {
	t := newTracker()
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	requests := make(chan request)
	go func() {
		defer close(requests)
		for {
			var r request
			if in.Decode(&r) != nil {
				return
			}
			requests <- r
		}
	}()

	// Keep one writer and the original FIFO order, except that cancellation
	// must be able to overtake requests waiting for the current inventory.
	var pending []request
	var active chan response
	for requests != nil || active != nil || len(pending) > 0 {
		var r request
		if active == nil && len(pending) > 0 {
			r, pending = pending[0], pending[1:]
		} else {
			select {
			case resp := <-active:
				active = nil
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
		if active != nil && r.Method != "CancelInventory" {
			pending = append(pending, r)
			continue
		}
		if r.Method == "Inventory" {
			active = make(chan response, 1)
			go func(done chan response) { done <- reply(t, r) }(active)
			continue
		}
		resp := reply(t, r)
		// A pipelined cancel may arrive just before Inventory registers
		// its cancel function. Never retry it against the next scan.
		for active != nil && r.Method == "CancelInventory" && resp.Value == false {
			select {
			case result := <-active:
				active = nil
				if out.Encode(result) != nil {
					return
				}
			case <-time.After(time.Millisecond):
				resp = reply(t, r)
			}
		}
		if out.Encode(resp) != nil {
			return
		}
	}
}
