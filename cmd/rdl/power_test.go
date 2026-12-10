package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/lintlabbuild/lint-rdl/internal/client"
)

// The CLI power commands go through the service. RDL_POWER_DRYRUN=1:
// the action is only logged, the test machine never sleeps.
func TestPowerCLIViaService(t *testing.T) {
	t.Setenv("RDL_POWER_DRYRUN", "1")
	sd, _ := setupEnv(t)
	cfg, _ := loadConfig()
	cfg.Power.CountdownSeconds = 1
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	// Without the service: a clear error.
	if out, code := rdl(t, "power", "status"); code == 0 || !strings.Contains(out, "rdl serve") {
		t.Fatalf("no service: %d %s", code, out)
	}
	var serveErr syncBuf
	served := make(chan int, 1)
	go func() { served <- run([]string{"serve"}, io.Discard, &serveErr) }()
	t.Cleanup(func() {
		if c, err := client.Find(sd); err == nil {
			c.Stop(context.Background())
			c.Close()
			<-served
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if c, err := client.Find(sd); err == nil {
			c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("service did not start: %s", serveErr.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if out, code := rdl(t, "power", "sleep"); code == 0 || !strings.Contains(out, "--confirm") {
		t.Fatalf("without --confirm: %d %s", code, out)
	}
	if out, code := rdl(t, "when-done", "shutdown"); code != 0 || !strings.Contains(out, "next downloads finish") {
		t.Fatalf("when-done: %d %s", code, out)
	}
	if out, _ := rdl(t, "power", "status"); !strings.Contains(out, "shut down") {
		t.Fatalf("status: %s", out)
	}
	if out, code := rdl(t, "cancel-power"); code != 0 || !strings.Contains(out, "Cancelled") {
		t.Fatalf("cancel: %d %s", code, out)
	}
	if out, code := rdl(t, "power", "sleep", "--confirm"); code != 0 || !strings.Contains(out, "in 1 s") {
		t.Fatalf("power now: %d %s", code, out)
	}
	deadline = time.Now().Add(10 * time.Second)
	for !strings.Contains(serveErr.String(), "would sleep now") {
		if time.Now().After(deadline) {
			t.Fatalf("dry run never fired:\n%s", serveErr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The "would sleep now" log line is written before the audit entry, so
	// wait for "fired" instead of reading the audit log once.
	var out string
	deadline = time.Now().Add(10 * time.Second)
	for {
		out, _ = rdl(t, "audit", "-n", "20")
		if strings.Contains(out, "fired") && strings.Contains(out, "cancel-power") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("audit:\n%s", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
