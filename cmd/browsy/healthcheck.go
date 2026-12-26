package main

import (
	"fmt"
	"net"
	"net/http"
	"time"
)

// healthcheck asks the running server's /api/health, for the image's
// HEALTHCHECK (the image has no curl or wget). It fails when the server does
// not answer or its database does not respond.
func healthcheck(addr string) error {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + loopbackAddr(addr) + "/api/health")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: %s", resp.Status)
	}
	return nil
}

// loopbackAddr turns a listen address (":8080", "0.0.0.0:8080", "[::]:8080")
// into one to connect to on this machine.
func loopbackAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
