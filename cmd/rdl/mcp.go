package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/adapters/mcp"
	"github.com/lintlabbuild/lint-rdl/internal/client"
	"github.com/lintlabbuild/lint-rdl/internal/command"
	"github.com/lintlabbuild/lint-rdl/internal/config"
)

// cmdMCP runs the MCP server on stdin/stdout. When the background service
// runs, every tool call goes there as "mcp:<client>" with the agent role,
// and downloads continue after the agent closes. Otherwise it runs the
// download engine itself: downloads run while the agent keeps it open, and
// unfinished ones resume with `rdl run` or `rdl serve`.
func cmdMCP(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("mcp")
	printCfg := fs.Bool("print-config", false, "")
	if _, err := parseInterspersed(fs, args); err != nil {
		return fmt.Errorf("usage: rdl mcp [--print-config]")
	}
	if *printCfg {
		exe, err := os.Executable()
		if err != nil {
			exe = "rdl"
		}
		cfg := map[string]any{"mcpServers": map[string]any{"rdl": map[string]any{"command": exe, "args": []string{"mcp"}}}}
		b, _ := json.MarshalIndent(cfg, "", "  ")
		fmt.Fprintf(stdout, "%s\n\nClaude Code: claude mcp add rdl -- %q mcp\n", b, exe)
		return nil
	}
	ctx, cancel := signalContext()
	defer cancel()
	if cl, err := client.Find(config.StateDir()); err == nil {
		defer cl.Close()
		s := &mcp.Server{D: cl, Name: "rdl", Version: version, Log: stderr, Power: loadPowerFlag()}
		fmt.Fprintln(stderr, "rdl mcp: ready (stdio), connected to the rdl service. Downloads continue after the agent closes.")
		return s.Serve(ctx, stdin, stdout)
	}
	a, err := openApp(true)
	if err != nil {
		return err
	}
	defer a.close()
	if len(a.paths.Roots) == 0 {
		return errNoRoots
	}
	// Agents see what remote users would see.
	a.disp.ShowFiles = a.cfg.BrowseShowFiles
	a.disp.Limits = command.Limits{CommandsPerMinute: 300, AgentCanPower: a.cfg.Power.AgentCanPower}
	a.m.Start()
	go func() {
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.m.Rescan()
			}
		}
	}()
	s := &mcp.Server{D: a.disp, Name: "rdl", Version: version, Log: stderr, Power: a.cfg.Power.AgentCanPower}
	fmt.Fprintln(stderr, "rdl mcp: ready (stdio). Unfinished downloads resume later with `rdl run` (or run `rdl serve` so they continue in the background).")
	return s.Serve(ctx, stdin, stdout)
}

// loadPowerFlag: power tools for agents only when power.agent_can_power
// is set (the service checks it again on every call).
func loadPowerFlag() bool {
	cfg, err := loadConfig()
	return err == nil && cfg.Power.AgentCanPower
}
