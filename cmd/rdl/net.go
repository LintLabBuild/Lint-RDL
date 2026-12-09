package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/lintlabbuild/lint-rdl/internal/config"
	"github.com/lintlabbuild/lint-rdl/internal/netif"
)

// adaptersFor turns the interfaces/metered config into the engine's
// adapter chooser (nil = the OS routes every connection as usual).
func adaptersFor(cfg *config.Config) func() ([]netif.Iface, error) {
	if cfg.Interfaces == netif.ModeOff || cfg.Interfaces == "" {
		return nil
	}
	mode, names, avoid := cfg.Interfaces, cfg.InterfaceNames, cfg.Metered != "allow"
	return func() ([]netif.Iface, error) {
		all, err := netif.List()
		if err != nil {
			return nil, err
		}
		return netif.Select(all, mode, names, avoid)
	}
}

// cmdNet: rdl net list [--json].
func cmdNet(args []string, w io.Writer) error {
	fs := newFlags("net")
	asJSON := fs.Bool("json", false, "")
	pos, err := parseInterspersed(fs, args)
	if err != nil || (len(pos) > 0 && pos[0] != "list") || len(pos) > 1 {
		return errors.New("usage: rdl net list [--json]")
	}
	all, err := netif.List()
	if err != nil {
		return err
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	var selErr error
	if f := adaptersFor(cfg); f != nil {
		picked, err := netif.Select(all, cfg.Interfaces, cfg.InterfaceNames, cfg.Metered != "allow")
		selErr = err
		for _, it := range picked {
			used[it.Name] = true
		}
	}
	if *asJSON {
		e := json.NewEncoder(w)
		e.SetIndent("", "  ")
		return e.Encode(all)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "#\tNAME\tSTATE\tADDRESSES\tGATEWAY\tINTERNET\tMETERED\tNOTE")
	for _, it := range all {
		st := "down"
		if it.Up {
			st = "up"
		}
		var addrs []string
		for _, a := range it.Addrs {
			if !a.IsLinkLocalUnicast() {
				addrs = append(addrs, a.String())
			}
		}
		var note []string
		switch {
		case it.Loopback:
			note = append(note, "loopback")
		case it.Tunnel:
			note = append(note, "VPN/tunnel (only used when listed by name)")
		}
		if used[it.Name] {
			note = append(note, "used by rdl")
		}
		inet := map[netif.Tri]string{netif.Yes: "default route", netif.No: "-", netif.Unknown: "unknown"}[it.DefaultRoute]
		gw := it.Gateway
		if gw == "" {
			gw = "-"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", it.Index, it.Name, st, orDash(strings.Join(addrs, " ")), gw, inet, it.Metered, strings.Join(note, "; "))
	}
	tw.Flush()
	switch {
	case selErr != nil:
		fmt.Fprintln(w, "\nconfig interfaces:", selErr)
	case cfg.Interfaces == netif.ModeOff || cfg.Interfaces == "":
		fmt.Fprintln(w, "\ninterfaces: off (every connection goes the way the OS routes it). See docs/NETWORK.md to spread segments over several adapters.")
	case len(used) == 0 && netif.ActiveTunnel(all) != "":
		fmt.Fprintf(w, "\ninterfaces: auto pins nothing while the VPN/tunnel %s is up (it would route around the VPN); rdl leaves routing to the OS. List adapters by name to override.\n", netif.ActiveTunnel(all))
	case len(used) == 0:
		fmt.Fprintln(w, "\ninterfaces: auto found fewer than two usable adapters, so rdl leaves routing to the OS.")
	default:
		fmt.Fprintln(w, "\nSegmented downloads (--segments N) spread their connections over the adapters marked \"used by rdl\".")
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
