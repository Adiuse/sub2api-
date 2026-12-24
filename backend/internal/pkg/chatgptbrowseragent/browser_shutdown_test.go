package chatgptbrowseragent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A real subprocess simulates a browser flushing its profile after Browser.close.
// This helper never opens a browser or website.
func TestBrowserShutdownChild(t *testing.T) {
	if os.Getenv("SUB2API_SHUTDOWN_TEST_CHILD") != "1" {
		return
	}
	var b [1]byte
	if _, err := io.ReadFull(os.Stdin, b[:]); err != nil {
		t.Fatal(err)
	}
	if b[0] != 'c' {
		t.Fatal("invalid close request")
	}
	time.Sleep(100 * time.Millisecond)
}

func TestBrowserCloseLetsProcessExitNormally(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserShutdownChild$")
	cmd.Env = append(os.Environ(), "SUB2API_SHUTDOWN_TEST_CHILD=1", "GORACE=atexit_sleep_ms=0")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	processDone := make(chan error, 1)
	go func() { processDone <- cmd.Wait(); close(done) }()
	defer func() {
		_ = stdin.Close()
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
	}()
	var u websocket.Upgrader
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		var req struct {
			ID     uint64 `json:"id"`
			Method string `json:"method"`
		}
		if err := conn.ReadJSON(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method != "Browser.close" {
			t.Errorf("unexpected command %s", req.Method)
			return
		}
		if _, err := stdin.Write([]byte{'c'}); err != nil {
			t.Error(err)
			return
		}
		if err := conn.WriteJSON(map[string]any{"id": req.ID, "result": map[string]any{}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, err := dialCDP(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{cdp: client, process: cmd, processDone: processDone, done: done}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-processDone; err != nil {
		t.Fatalf("browser was killed instead of exiting after close: %v", err)
	}
	if !cmd.ProcessState.Success() {
		t.Fatal("expected normal exit")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserCloseForcesUnresponsiveProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserShutdownChild$")
	cmd.Env = append(os.Environ(), "SUB2API_SHUTDOWN_TEST_CHILD=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	processDone := make(chan error, 1)
	go func() { processDone <- cmd.Wait(); close(done) }()
	defer func() {
		_ = stdin.Close()
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
	}()
	var u websocket.Upgrader
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		var req struct {
			ID     uint64 `json:"id"`
			Method string `json:"method"`
		}
		if err := conn.ReadJSON(&req); err != nil {
			t.Error(err)
			return
		}
		if req.Method != "Browser.close" {
			t.Errorf("unexpected command %s", req.Method)
			return
		}
		// Acknowledge, but deliberately leave the child blocked on stdin.
		if err := conn.WriteJSON(map[string]any{"id": req.ID, "result": map[string]any{}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client, err := dialCDP(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	a := &Agent{cdp: client, process: cmd, processDone: processDone, done: done}
	start := time.Now()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 5*time.Second {
		t.Fatal("forced termination before grace period")
	}
	if err := <-processDone; err == nil {
		t.Fatal("unresponsive child should be forcibly stopped")
	}
	if cmd.ProcessState.Success() {
		t.Fatal("expected forced exit")
	}
}
