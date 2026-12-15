// chatgpt-browser opens the genuine ChatGPT site in an operator-selected
// real local browser profile. It does not read browser state, automate login,
// expose a debugging interface, or connect a ChatGPT account to the gateway.
package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const (
	chatGPTURL = "https://chatgpt.com/"
	scheme     = "sub2api-chatgpt"
	handlerID  = "sub2api-chatgpt-browser.desktop"
)

var profileName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

var browserCommands = map[string][]string{
	"chrome":   {"google-chrome-stable", "google-chrome"},
	"chromium": {"chromium", "chromium-browser"},
	"edge":     {"microsoft-edge-stable", "microsoft-edge"},
}

type selection struct {
	Browser string
	Profile string
}

func parseLaunch(raw string) (selection, error) {
	if len(raw) > 256 {
		return selection{}, errors.New("invalid launch address")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != scheme || u.Host != "open" ||
		u.User != nil || u.Path != "" || u.Fragment != "" || u.Opaque != "" {
		return selection{}, errors.New("invalid launch address")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 2 || len(q["browser"]) != 1 || len(q["profile"]) != 1 {
		return selection{}, errors.New("invalid launch parameters")
	}
	s := selection{Browser: q.Get("browser"), Profile: q.Get("profile")}
	if len(browserCommands[s.Browser]) == 0 || !profileName.MatchString(s.Profile) {
		return selection{}, errors.New("unsupported browser or invalid profile name")
	}
	return s, nil
}

// Ensure the launcher never opens a path supplied directly by the website.
func profileDir(configRoot string, s selection) (string, error) {
	if len(browserCommands[s.Browser]) == 0 || !profileName.MatchString(s.Profile) || !filepath.IsAbs(configRoot) {
		return "", errors.New("invalid local profile selection")
	}
	current := configRoot
	for index, segment := range []string{"sub2api", "chatgpt-browser", "profiles", s.Browser, s.Profile} {
		current = filepath.Join(current, segment)
		if err := os.Mkdir(current, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("local profile path is not an ordinary directory")
		}
		if index > 0 && info.Mode().Perm()&0077 != 0 {
			return "", errors.New("local profile directory must be private to its owner")
		}
	}
	return current, nil
}

func browserArgs(dir string) []string {
	return []string{"--user-data-dir=" + dir, "--new-window", chatGPTURL}
}

func requestConsent(in io.Reader, out io.Writer, s selection) (bool, error) {
	if _, err := fmt.Fprintf(out, "Open ChatGPT using local %s profile %q? [y/N] ", s.Browser, s.Profile); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(io.LimitReader(in, 64)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(line), "y"), nil
}

func launch(raw string) error {
	s, err := parseLaunch(raw)
	if err != nil {
		return err
	}
	approved, err := requestConsent(os.Stdin, os.Stdout, s)
	if err != nil || !approved {
		return err
	}
	var executable string
	for _, name := range browserCommands[s.Browser] {
		if candidate, err := exec.LookPath(name); err == nil {
			executable = candidate
			break
		}
	}
	if executable == "" {
		return errors.New("selected browser is not installed")
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir, err := profileDir(root, s)
	if err != nil {
		return err
	}
	cmd := exec.Command(executable, browserArgs(dir)...)
	// Keep the native browser process running independently of this launcher.
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func desktopEntry(executable string) (string, error) {
	// No shell interpolation or arbitrary desktop Entry field codes.
	if !filepath.IsAbs(executable) || strings.ContainsAny(executable, "\r\n\t\\\"%$`") {
		return "", errors.New("install the launcher in an ordinary absolute file path")
	}
	return "[Desktop Entry]\nType=Application\nName=Sub2API ChatGPT Browser\n" +
		"Exec=\"" + executable + "\" %u\nTerminal=true\nNoDisplay=true\n" +
		"MimeType=x-scheme-handler/" + scheme + ";\n", nil
}

func installHandler() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	entry, err := desktopEntry(executable)
	if err != nil {
		return err
	}
	current, err := user.Current()
	if err != nil {
		return err
	}
	home, err := os.OpenRoot(current.HomeDir)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	base := filepath.Join(current.HomeDir, ".local", "share")
	if configured := os.Getenv("XDG_DATA_HOME"); configured != "" {
		base = configured
	}
	rel, err := filepath.Rel(current.HomeDir, base)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("XDG_DATA_HOME must be inside the current home directory")
	}
	applications := filepath.Join(rel, "applications")
	if err := home.MkdirAll(applications, 0700); err != nil {
		return err
	}
	dir, err := home.OpenRoot(applications)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	name := ".sub2api-" + rand.Text()
	file, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Remove(name) }()
	_, writeErr := file.WriteString(entry)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	if err := dir.Rename(name, handlerID); err != nil {
		return err
	}
	return exec.Command("xdg-mime", "default", handlerID, "x-scheme-handler/"+scheme).Run()
}

func run(args []string) error {
	if runtime.GOOS != "linux" {
		return errors.New("the dedicated local profile launcher currently supports Linux only")
	}
	if len(args) != 1 {
		return errors.New("use --install-handler or a Sub2API ChatGPT launch address")
	}
	if args[0] == "--install-handler" {
		return installHandler()
	}
	return launch(args[0])
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ChatGPT browser:", err)
		os.Exit(1)
	}
}
