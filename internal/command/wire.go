package command

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/lintlabbuild/lint-rdl/internal/engine"
	"github.com/lintlabbuild/lint-rdl/internal/places"
	"github.com/lintlabbuild/lint-rdl/internal/policy"
	"github.com/lintlabbuild/lint-rdl/internal/power"
	"github.com/lintlabbuild/lint-rdl/internal/state"
)

// DiskRow is one save folder's free space (the data of "disk").
type DiskRow struct {
	Folder string `json:"folder"`
	policy.DiskInfo
}

// WireResult is a Result as it travels over the local API: Data is kept
// raw until the receiver knows which command it answers.
type WireResult struct {
	OK      bool            `json:"ok"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// Decode turns a WireResult back into the Result the Dispatcher returned
// for the command name, with Data of the same Go type (so a client sees
// exactly what an in-process caller sees). Unknown commands keep generic
// JSON values.
func (w WireResult) Decode(name string, args []string) (Result, error) {
	r := Result{OK: w.OK, Message: w.Message}
	if len(w.Data) == 0 || string(w.Data) == "null" {
		return r, nil
	}
	t := reflect.TypeFor[any]()
	switch name {
	case "probe":
		t = reflect.TypeFor[*engine.ProbeResult]()
	case "add":
		t = reflect.TypeFor[*state.Job]()
	case "list", "wait":
		t = reflect.TypeFor[[]engine.JobView]()
	case "status", "move":
		t = reflect.TypeFor[engine.JobView]()
	case "folders":
		t = reflect.TypeFor[[]policy.SaveFolder]()
	case "ls":
		t = reflect.TypeFor[[]policy.Entry]()
	case "mkdir":
		t = reflect.TypeFor[string]()
	case "children":
		t = reflect.TypeFor[[]string]()
	case "suggest":
		t = reflect.TypeFor[[]places.Suggestion]()
	case "why":
		t = reflect.TypeFor[map[string]string]()
	case "verify":
		t = reflect.TypeFor[map[string]any]()
	case "disk":
		t = reflect.TypeFor[[]DiskRow]()
	case "whoami":
		t = reflect.TypeFor[Identity]()
	case "when-done", "power", "cancel-power":
		t = reflect.TypeFor[power.Status]()
	case "parent":
		t = reflect.TypeFor[string]()
		if len(args) == 0 || args[0] == "list" {
			t = reflect.TypeFor[[]string]()
		}
	}
	p := reflect.New(t)
	if err := json.Unmarshal(w.Data, p.Interface()); err != nil {
		return r, fmt.Errorf("decode %s result: %w", name, err)
	}
	r.Data = p.Elem().Interface()
	return r, nil
}
