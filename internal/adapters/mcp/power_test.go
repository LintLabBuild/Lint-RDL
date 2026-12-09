package mcp

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/power"
)

type noopPower struct{}

func (noopPower) Check(power.Action) error { return nil }
func (noopPower) Run(power.Action) error   { return nil }

func toolNames(c *client) map[string]bool {
	m := c.call("tools/list", map[string]any{})
	names := map[string]bool{}
	for _, x := range m["result"].(map[string]any)["tools"].([]any) {
		names[x.(map[string]any)["name"].(string)] = true
	}
	return names
}

// Agents get when_done and cancel_power only with power.agent_can_power,
// and never "power now".
func TestPowerToolsOnlyWhenAllowed(t *testing.T) {
	f := setup(t)
	f.disp.Power = &power.Controller{Exec: noopPower{}, Countdown: time.Minute}
	c := newClient(t, &Server{D: f.disp, Name: "rdl", Version: "test", Power: true})
	c.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "a"}, "capabilities": map[string]any{}})
	names := toolNames(c)
	if !names["when_done"] || !names["cancel_power"] || names["power"] {
		t.Fatalf("tools: %v", names)
	}
	// The dispatcher still refuses while agent_can_power is off.
	if v, isErr := c.tool("when_done", map[string]any{"action": "sleep"}); !isErr || !strings.Contains(fmt.Sprint(v), "not allowed") {
		t.Fatalf("allowed without agent_can_power: %v", v)
	}
	f.disp.Limits.AgentCanPower = true
	if v, isErr := c.tool("when_done", map[string]any{"action": "shutdown"}); isErr || !strings.Contains(fmt.Sprint(v), "shut down") {
		t.Fatalf("when_done: %v", v)
	}
	if v, isErr := c.tool("cancel_power", map[string]any{}); isErr || !strings.Contains(fmt.Sprint(v), "Cancelled") {
		t.Fatalf("cancel_power: %v", v)
	}
}
