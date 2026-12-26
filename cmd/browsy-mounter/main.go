// browsy-mounter mounts and unmounts the disks listed in its config file, on
// request from Browsy over a local socket. It runs on the host as root (a
// systemd service), outside Docker. See deploy/host-setup.md, step 11.
//
//	browsy-mounter [-config /etc/browsy-mounter.conf]          run the service
//	browsy-mounter [-config …] check                           check the config, show disks
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/GatoSerio/browsy/internal/mounter"
)

var version = "dev"

func main() {
	cfgPath := flag.String("config", "/etc/browsy-mounter.conf", "config file")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	log.SetFlags(0)
	if *showVersion {
		fmt.Println(version)
		return
	}
	cfg, err := mounter.LoadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("browsy-mounter: %s: %v", *cfgPath, err)
	}
	m := mounter.NewManager(cfg, nil)
	passwd, _ := os.ReadFile("/etc/passwd")
	warnings := cfg.Warnings(string(passwd))

	if flag.Arg(0) == "check" {
		group := "none: owned by the first allowed user"
		if cfg.SocketGID > 0 {
			group = fmt.Sprint(cfg.SocketGID)
		}
		fmt.Printf("Config OK: %d disks, mounted under %s, socket %s (allowed users %v, socket group %s).\n\n", len(cfg.Disks), cfg.Root, cfg.Socket, cfg.AllowUIDs, group)
		for _, w := range warnings {
			fmt.Printf("Warning: %s.\n\n", w)
		}
		pathErr := m.CheckPaths(false)
		if pathErr != nil && !errors.Is(pathErr, fs.ErrNotExist) {
			fmt.Printf("PROBLEM: %v\nThe service won't start until this is fixed.\n\n", pathErr)
		} else {
			pathErr = nil
		}
		st := m.Status()
		for _, d := range st.Disks {
			state := "not plugged in"
			switch {
			case d.Other != "":
				state = "folder used by something else: " + d.Other
			case d.Mounted:
				state = "mounted " + map[string]string{"ro": "read-only", "rw": "writable"}[d.Mode]
			case d.Present:
				state = "plugged in, not mounted"
			}
			fmt.Printf("  %-14s %-8s %s\n", d.Name, d.FS, state)
		}
		if len(st.Unknown) > 0 {
			fmt.Println("\nUSB disks not in the config (add a line to manage one):")
			for _, u := range st.Unknown {
				note := ""
				if u.MountedAt != "" {
					note = "   # now mounted at " + u.MountedAt
				}
				fmt.Printf("  %s%s\n", u.Line, note)
			}
		}
		if pathErr != nil {
			os.Exit(1)
		}
		return
	}

	if os.Geteuid() != 0 {
		log.Fatal("browsy-mounter: must run as root (it mounts disks)")
	}
	// Refuse to run where someone other than root could swap the folders
	// the helper mounts in or serves its socket from.
	if err := m.CheckPaths(true); err != nil {
		log.Fatalf("browsy-mounter: %v", err)
	}
	m.Prepare()
	l, err := m.Listen()
	if err != nil {
		log.Fatalf("browsy-mounter: %v", err)
	}
	log.Printf("browsy-mounter %s: %d disks, socket %s", version, len(cfg.Disks), cfg.Socket)
	for _, w := range warnings {
		log.Printf("browsy-mounter: warning: %s", w)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := m.Serve(ctx, l); err != nil {
		log.Fatalf("browsy-mounter: %v", err)
	}
}
