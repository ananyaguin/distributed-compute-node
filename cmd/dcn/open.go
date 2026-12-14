package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"dcn/internal/api"
	"dcn/internal/apps"
	"dcn/internal/client"
	"dcn/internal/tunnel"
)

func cmdOpen(args []string) error {
	fs := flag.NewFlagSet("open", flag.ExitOnError)
	on := fs.String("on", "", "machine to run it on (default: the best idle one)")
	relayOnly := fs.Bool("relay", false, "always go through the hub, even when the machine is reachable directly")
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(args[1:], args[0])
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: swarm open <app> [--on machine]   (see swarm apps)")
	}
	c, err := hubClient()
	if err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	v, err := c.OpenSession(api.SessionRequest{App: fs.Arg(0), On: *on})
	if err != nil {
		return err
	}
	defer c.CloseSession(v.ID)
	fmt.Fprintf(os.Stderr, "opening %s on %s ", v.App, v.Node)
	for v.State == "starting" {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
		fmt.Fprint(os.Stderr, ".")
		if v, err = c.Session(v.ID); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stderr)
	if v.State != "running" {
		return fmt.Errorf("%s could not open %s: %s", v.Node, v.App, v.Error)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	route := ""
	dial := func() (net.Conn, error) {
		if !*relayOnly {
			if conn, err := tunnel.DialDirect(ctx, v.Addrs, v.Fingerprint, v.Token); err == nil {
				route = "direct"
				return conn, nil
			}
		}
		conn, err := c.Relay(ctx, v.ID)
		if err != nil {
			return nil, err
		}
		route = "through the hub"
		return conn, tunnel.Hello(conn, v.Token)
	}
	go func() {
		for {
			local, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				remote, err := dial()
				if err != nil {
					fmt.Fprintln(os.Stderr, "swarm:", err)
					local.Close()
					return
				}
				tunnel.Pipe(local, remote)
			}()
		}
	}()
	viewer, err := apps.Viewer(v.Display, ln.Addr().String(), v.Program, v.App)
	if err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() { viewer.Wait(); close(exited) }()
	fmt.Fprintf(os.Stderr, "%s is running on %s and shows here; Ctrl+C closes it\n", v.App, v.Node)
	if v.Display == "rdp" {
		fmt.Fprintf(os.Stderr, "sign in with %s's Windows account when asked\n", v.Node)
	}
	quick := time.Now().Add(3 * time.Second) // browsers and `open` hand off and exit at once
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	shown := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-exited:
			if time.Now().After(quick) {
				return nil // the viewer window was closed
			}
			exited = nil
		case <-tick.C:
			if route != "" && !shown {
				fmt.Fprintf(os.Stderr, "connected %s\n", route)
				shown = true
			}
			if s, err := c.Session(v.ID); err == nil && s.State == "ended" {
				fmt.Fprintf(os.Stderr, "%s closed on %s %s\n", v.App, v.Node, s.Error)
				return nil
			}
		}
	}
}

func cmdClose(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: swarm close <session>")
	}
	c, err := hubClient()
	if err != nil {
		return err
	}
	return c.CloseSession(args[0])
}

func cmdApps() error {
	c, err := hubClient()
	if err != nil {
		return err
	}
	nodes, err := c.Nodes()
	if err != nil {
		return err
	}
	byApp := map[string][]string{}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "MACHINE\tSHOWS APPS BY\tFREE RAM\tAPPS")
	for _, n := range nodes {
		d := n.Info.Display
		if d == "" {
			d = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%.1f GB\t%s\n", n.Info.Name, d, float64(n.Info.FreeMemMB)/1024, strings.Join(n.Info.Apps, " "))
		if n.State == "online" && n.Info.Display != "" {
			for _, a := range n.Info.Apps {
				byApp[a] = append(byApp[a], n.Info.Name)
			}
		}
	}
	w.Flush()
	var names []string
	for a := range byApp {
		names = append(names, a)
	}
	sort.Strings(names)
	if len(names) == 0 {
		fmt.Println("\nno machine offers apps yet: on Linux install Xpra; on Windows Pro turn on Remote Desktop; on a Mac turn on Screen Sharing")
		return nil
	}
	fmt.Printf("\nopen one with: swarm open %s\n", names[0])
	return nil
}

func printSessions(c *client.Client) {
	ss, err := c.Sessions()
	if err != nil || len(ss) == 0 {
		return
	}
	fmt.Println()
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "APP SESSION\tAPP\tON\tFOR\tSTATE")
	for _, s := range ss {
		if s.State != "ended" {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.ID, s.App, s.Node, s.By, s.State)
		}
	}
	w.Flush()
}
