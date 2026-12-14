package chatgptbrowseragent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLaunchSettings(t *testing.T) {
	for _, endpoint := range []string{"", "http://localhost:8080", "socks5://127.0.0.1:1080"} {
		c, err := normalizeConfig(Config{Browser: "chrome", Profile: "work", Proxy: endpoint, Locale: "en-US", UserAgent: "Example", Timezone: "UTC"})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(c.LaunchSettings())
		var saved LaunchSettings
		if err != nil || json.Unmarshal(raw, &saved) != nil || !saved.Valid() || saved != c.LaunchSettings() {
			t.Fatal("profile settings round trip failed")
		}
		args := strings.Join(launchArgs("work", c), " ")
		if strings.Contains(args, "--proxy-server="+endpoint) != (endpoint != "") || !strings.Contains(args, "--lang=en-US") || !strings.Contains(args, "--user-agent=Example") {
			t.Fatal("unexpected browser launch options")
		}
	}
	for _, endpoint := range []string{"http://user:secret@host:80", "http://host:65536", "socks5://host:0", "http://host:80?secret", "http://host:80;direct://"} {
		if _, err := normalizeConfig(Config{Proxy: endpoint}); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unsafe endpoint or error")
		}
	}
}
