//go:build plugin

package main

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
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
func main() {
	t := &Tracker{}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var r request
		if in.Decode(&r) != nil {
			return
		}
		v, err := dispatch(t, r)
		resp := response{ID: r.ID, Value: v}
		if err != nil {
			resp.Error = err.Error()
		}
		if out.Encode(resp) != nil {
			return
		}
	}
}
