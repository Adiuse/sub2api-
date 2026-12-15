package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseLaunch(t *testing.T) {
	const prefix = "sub2api-chatgpt://open?"
	got, err := parseLaunch(prefix + "browser=chromium&profile=work_1")
	if err != nil || got != (selection{Browser: "chromium", Profile: "work_1"}) {
		t.Fatalf("valid launch: %#v %v", got, err)
	}

	for _, raw := range []string{
		"https://chatgpt.com/",
		prefix + "browser=chrome",
		prefix + "browser=chrome&profile=default&profile=other",
		prefix + "browser=chrome&browser=edge&profile=default",
		prefix + "browser=chrome&profile=%2e%2e%2fsecret",
		prefix + "browser=chrome&profile=%2Ftmp",
		prefix + "browser=chrome&profile=-flag",
		prefix + "browser=chrome&profile=Default",
		prefix + "browser=chrome&profile=" + strings.Repeat("a", 33),
		prefix + "browser=chrome&profile=default&url=https%3A%2F%2Fexample.com",
		prefix + "browser=chrome&profile=default#fragment",
		"sub2api-chatgpt://other?browser=chrome&profile=default",
		"sub2api-chatgpt://user@open?browser=chrome&profile=default",
		"sub2api-chatgpt://open/path?browser=chrome&profile=default",
		prefix + "browser=unknown&profile=default",
	} {
		if _, err := parseLaunch(raw); err == nil {
			t.Errorf("unexpected acceptance of %q", raw)
		}
	}
}

func TestLocalProfileIsolationAndNativeArguments(t *testing.T) {
	root := t.TempDir()
	a, err := profileDir(root, selection{Browser: "chrome", Profile: "personal"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := profileDir(root, selection{Browser: "chrome", Profile: "work"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := profileDir(root, selection{Browser: "chromium", Profile: "personal"})
	if err != nil {
		t.Fatal(err)
	}
	if a == b || a == c || b == c {
		t.Fatal("profiles must be isolated by browser and name")
	}
	again, err := profileDir(root, selection{Browser: "chrome", Profile: "personal"})
	if err != nil || again != a {
		t.Fatal("reopening must retain the same profile")
	}
	info, err := os.Stat(a)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("expected private profile directory: %v %v", info, err)
	}
	want := []string{"--user-data-dir=" + a, "--new-window", "https://chatgpt.com/"}
	if !reflect.DeepEqual(browserArgs(a), want) {
		t.Fatal("unexpected browser arguments")
	}
	link := filepath.Join(filepath.Dir(a), "linked")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	if _, err := profileDir(root, selection{Browser: "chrome", Profile: "linked"}); err == nil {
		t.Fatal("must reject a symlink profile")
	}
}

func TestConsentIsExplicit(t *testing.T) {
	s := selection{Browser: "chrome", Profile: "personal"}
	for _, input := range []string{"", "n\n", "yes\n", "y extra\n"} {
		var out bytes.Buffer
		got, err := requestConsent(strings.NewReader(input), &out, s)
		if err != nil || got {
			t.Fatalf("unexpected consent for %q: %v %v", input, got, err)
		}
	}
	got, err := requestConsent(strings.NewReader("y\n"), &bytes.Buffer{}, s)
	if err != nil || !got {
		t.Fatal("explicit confirmation should allow launch")
	}
}

func TestDesktopEntry(t *testing.T) {
	entry, err := desktopEntry("/home/user/My Apps/chatgpt-browser")
	if err != nil || !strings.Contains(entry, "Exec=\"/home/user/My Apps/chatgpt-browser\" %u") ||
		!strings.Contains(entry, "Terminal=true") {
		t.Fatalf("unexpected handler entry: %q %v", entry, err)
	}
	for _, unsafe := range []string{"relative", "/tmp/x%u", "/tmp/x\nExec=extra", "/tmp/\"quoted"} {
		if _, err := desktopEntry(unsafe); err == nil {
			t.Errorf("unsafe handler path accepted: %q", unsafe)
		}
	}
}
