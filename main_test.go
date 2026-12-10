package main

import (
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"
)

// A request that is still running when the stop signal comes gets its answer, and serve returns
// only after that (the host may stop the program as soon as main returns).
func TestShutdownWaitsForRunningRequests(t *testing.T) {
	started := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		time.Sleep(500 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan os.Signal, 1)
	served := make(chan error, 1)
	go func() { served <- serve(newServer(handler), listener, stop) }()

	answer := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + listener.Addr().String() + "/")
		if err != nil {
			answer <- "error: " + err.Error()
			return
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		answer <- string(raw)
	}()
	<-started
	stop <- syscall.SIGTERM
	select {
	case err := <-served:
		t.Fatalf("serve returned (%v) while a request was still running", err)
	case <-time.After(200 * time.Millisecond):
	}
	if got := <-answer; got != "done" {
		t.Errorf("the running request got %q, want done", got)
	}
	if err := <-served; err != nil {
		t.Errorf("serve: %v", err)
	}
}

func TestServerHasTimeLimits(t *testing.T) {
	s := newServer(http.NotFoundHandler())
	if s.ReadTimeout == 0 || s.WriteTimeout <= ANTHROPIC_TIMEOUT || s.IdleTimeout == 0 || s.ReadHeaderTimeout == 0 {
		t.Errorf("time limits: read %v, write %v, idle %v, header %v", s.ReadTimeout, s.WriteTimeout, s.IdleTimeout, s.ReadHeaderTimeout)
	}
}
