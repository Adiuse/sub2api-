package chatgptbrowseragent

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestProfileLockIsExclusiveAndReleased(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".agent.lock")
	first, err := acquireProfileLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireProfileLock(path); err == nil {
		t.Fatal("second Agent acquired the same browser profile lock")
	}
	if err := releaseProfileLock(first); err != nil {
		t.Fatal(err)
	}
	second, err := acquireProfileLock(path)
	if err != nil {
		t.Fatalf("profile lock was not released: %v", err)
	}
	if err := releaseProfileLock(second); err != nil {
		t.Fatal(err)
	}
}

func TestProfileLockRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, []byte("untouched"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".agent.lock")
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symlink privilege unavailable")
		}
		t.Fatal(err)
	}
	if f, err := acquireProfileLock(path); err == nil {
		_ = releaseProfileLock(f)
		t.Fatal("symlink lock accepted")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0644 {
		t.Fatal("symlink target permissions changed")
	}
}

func TestNormalizeConfig(t *testing.T) {
	got, err := normalizeConfig(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Browser != "chromium" || got.Profile != "default" || got.StartupTimeout != 25*time.Second {
		t.Fatalf("unexpected defaults: %#v", got)
	}
	if _, err := normalizeConfig(Config{Browser: "firefox"}); err == nil {
		t.Fatal("unsupported browser accepted")
	}
	if _, err := normalizeConfig(Config{Profile: "../escape"}); err == nil {
		t.Fatal("path traversal profile accepted")
	}
	if _, err := normalizeConfig(Config{ConfigRoot: "relative"}); err == nil {
		t.Fatal("relative config root accepted")
	}
	if _, err := normalizeConfig(Config{Locale: "en-US" + string([]byte{13, 10}) + "X-Injected: yes"}); err == nil {
		t.Fatal("invalid locale accepted")
	}
	if _, err := normalizeConfig(Config{Timezone: "Not/A_Timezone"}); err == nil {
		t.Fatal("invalid timezone accepted")
	}
	if _, err := normalizeConfig(Config{StartupTimeout: 61 * time.Second}); err == nil {
		t.Fatal("excessive startup timeout accepted")
	}
}

func TestEnsureProfileDirIsPrivateAndIsolated(t *testing.T) {
	root := t.TempDir()
	first, err := ensureProfileDir(root, "chromium", "personal")
	if err != nil {
		t.Fatal(err)
	}
	second, err := ensureProfileDir(root, "chromium", "work")
	if err != nil {
		t.Fatal(err)
	}
	third, err := ensureProfileDir(root, "chrome", "personal")
	if err != nil {
		t.Fatal(err)
	}
	if first == second || first == third || second == third {
		t.Fatal("browser profiles must be isolated by browser and profile name")
	}
	info, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
		t.Fatalf("profile permissions = %o, want 700", info.Mode().Perm())
	}
	link := filepath.Join(filepath.Dir(first), "linked")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symlink privilege unavailable")
		}
		t.Fatal(err)
	}
	if _, err := ensureProfileDir(root, "chromium", "linked"); err == nil {
		t.Fatal("symlink profile directory accepted")
	}
}

func TestBrowserArgsUseLoopbackDevToolsAndPersistentProfile(t *testing.T) {
	profile := "/home/user/.config/sub2api/profile"
	got := browserArgs(profile)
	want := []string{
		"--user-data-dir=" + profile,
		"--remote-debugging-address=127.0.0.1",
		"--remote-debugging-port=0",
		"--no-first-run",
		"--no-default-browser-check",
		"--new-window",
		"about:blank",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("browser args = %#v, want %#v", got, want)
	}
	for _, arg := range got {
		if strings.Contains(arg, "remote-allow-origins=*") || strings.Contains(arg, "ignore-certificate-errors") {
			t.Fatalf("unsafe browser argument present: %s", arg)
		}
	}
}

func TestBuildOperationRequestAllowsOnlyTypedContractV1(t *testing.T) {
	body := []byte(`{"action":"next","messages":[]}`)
	for _, request := range []Request{
		{Method: "GET", Path: "/backend-api/me"},
		{Method: "GET", Path: "/backend-api/files"},
		{Method: "DELETE", Path: "/backend-api/me"},
		{Method: "POST", Path: "/backend-api/f/conversation", Headers: map[string]string{"Authorization": "Bearer secret"}},
	} {
		var op OperationID
		if request.Method == "GET" && request.Path == "/backend-api/models" {
			op = OperationModelsList
		}
		if request.Method == "POST" && request.Path == "/backend-api/f/conversation" {
			op = OperationConversationCreate
		}
		if op == "" {
			if _, _, err := buildOperationRequest(op, request.Body, "device"); err == nil {
				t.Errorf("unregistered operation accepted: %#v", request)
			}
		}
	}
	if _, _, err := buildOperationRequest(OperationModelsList, []byte(`{}`), "device"); err == nil {
		t.Fatal("GET operation accepted a request body")
	}
	if _, _, err := buildOperationRequest(OperationConversationCreate, body, "device"); err == nil {
		t.Fatal("malformed conversation payload accepted")
	}
}

func TestOperationHeaderValidationRejectsCallerControlledHeaders(t *testing.T) {
	for _, headers := range []map[string]string{
		{"authorization": "Bearer secret"},
		{"cookie": "session=secret"},
		{"origin": "https://evil.example"},
		{"accept": "text/html"},
		{"x-oai-sentinel-token": "forbidden"},
	} {
		request := browserRequest{OperationID: OperationModelsList, Method: http.MethodGet, Path: "/backend-api/models", Headers: headers}
		if _, err := validateOperationRequest(request); err == nil {
			t.Errorf("unsafe operation headers accepted: %#v", headers)
		}
	}
}

func TestReadDevToolsPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "DevToolsActivePort")
	if err := os.WriteFile(path, []byte("43127"+string(byte(10))+"/devtools/browser/abc"+string(byte(10))), 0600); err != nil {
		t.Fatal(err)
	}
	port, err := readDevToolsPort(path)
	if err != nil || port != 43127 {
		t.Fatalf("port = %d, err = %v", port, err)
	}
	for _, value := range []string{
		"",
		"0" + string(byte(10)) + "/path" + string(byte(10)),
		"70000" + string(byte(10)) + "/path" + string(byte(10)),
		"not-a-port" + string(byte(10)) + "/path" + string(byte(10)),
		"43127" + string(byte(10)),
	} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readDevToolsPort(path); err == nil {
			t.Errorf("invalid DevTools marker accepted: %q", value)
		}
	}
}

func TestFetchExpressionUsesBrowserFetchWithoutDOMAutomation(t *testing.T) {
	expression := fetchExpression(`{"request_id":"r1","method":"GET","path":"/backend-api/models","headers":{}}`)
	for _, required := range []string{
		"fetch(input.path",
		`credentials: "include"`,
		`mode: "same-origin"`,
		"getReader()",
		"__sub2apiAgentEmit",
	} {
		if !strings.Contains(expression, required) {
			t.Errorf("fetch expression missing %q", required)
		}
	}
	for _, forbidden := range []string{"document.querySelector", "getElementById", "innerText", "click()"} {
		if strings.Contains(expression, forbidden) {
			t.Errorf("fetch expression must not use DOM automation: %q", forbidden)
		}
	}
}

func TestFilterResponseHeadersDropsCookiesAndUnsafeValues(t *testing.T) {
	newline := string([]byte{13, 10})
	got := filterResponseHeaders(map[string]string{
		"content-type": "text/event-stream",
		"set-cookie":   "session=secret",
		"x-request-id": "req-1",
		"retry-after":  "5" + newline + "Injected: yes",
	})
	if len(got) != 2 || got["content-type"] != "text/event-stream" || got["x-request-id"] != "req-1" {
		t.Fatalf("unexpected filtered response headers: %#v", got)
	}
}
