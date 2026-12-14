package chatgptbrowseragent

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"os/exec"
	"testing"
)

// Collect the actual toolchain's unified formatting diff in one CI diagnostic.
// Compression keeps large whitespace-only patches within the job log limit.
func TestBrowserIntegrationFormatting(t *testing.T) {
	args := []string{
		"-d",
		"../../../cmd/chatgpt-browser-agent/main.go",
		"../../../cmd/chatgpt-browser/main.go",
		"../../../cmd/chatgpt-browser/main_test.go",
		"../../../internal/handler/local_openai.go",
		"../../../internal/handler/local_openai_attachments.go",
		"../../../internal/handler/local_openai_batch.go",
		"../../../internal/handler/local_openai_batch_test.go",
		"../../../internal/handler/local_openai_items.go",
		"../../../internal/handler/local_openai_items_test.go",
		"../../../internal/handler/local_openai_long_context.go",
		"../../../internal/handler/local_openai_long_context_test.go",
		"../../../internal/handler/local_openai_response_storage_test.go",
		"../../../internal/handler/local_openai_responses.go",
		"../../../internal/handler/local_openai_test.go",
		"../../../internal/handler/local_openai_variations.go",
		"../../../internal/handler/openai_gateway_browser_agent.go",
		"../../../internal/pkg/chatgptbrowseragent/agent.go",
		"../../../internal/pkg/chatgptbrowseragent/agent_test.go",
		"../../../internal/pkg/chatgptbrowseragent/cdp.go",
		"../../../internal/pkg/chatgptbrowseragent/contract.go",
		"../../../internal/pkg/chatgptbrowseragent/contract_test.go",
		"../../../internal/pkg/chatgptbrowseragent/local_supervisor.go",
		"../../../internal/pkg/chatgptbrowseragent/local_supervisor_test.go",
		"../../../internal/pkg/chatgptbrowseragent/lock_linux.go",
		"../../../internal/pkg/chatgptbrowseragent/lock_other.go",
		"../../../internal/pkg/chatgptbrowseragent/operations.go",
		"../../../internal/pkg/chatgptbrowseragent/reconnect_test.go",
		"../../../internal/pkg/chatgptbrowseragent/remote.go",
		"../../../internal/pkg/chatgptbrowseragent/remote_test.go",
		"../../../internal/pkg/chatgptweb/attachments.go",
		"../../../internal/pkg/chatgptweb/attachments_test.go",
		"../../../internal/pkg/chatgptweb/broker.go",
		"../../../internal/pkg/chatgptweb/broker_contract_test.go",
		"../../../internal/pkg/chatgptweb/broker_test.go",
		"../../../internal/pkg/chatgptweb/browser_agent_bridge.go",
		"../../../internal/pkg/chatgptweb/browser_agent_bridge_test.go",
		"../../../internal/pkg/chatgptweb/client.go",
		"../../../internal/pkg/chatgptweb/client_test.go",
		"../../../internal/pkg/localopenai/batch.go",
		"../../../internal/pkg/localopenai/batch_test.go",
		"../../../internal/pkg/localopenai/blob.go",
		"../../../internal/pkg/localopenai/long_context.go",
		"../../../internal/pkg/localopenai/long_context_test.go",
		"../../../internal/pkg/localopenai/store.go",
		"../../../internal/repository/local_openai_integration_test.go",
		"../../../internal/server/routes/gateway_local_openai_test.go",
		"../../../internal/service/browser_agent_transport_test.go",
		"../../../internal/service/chatgpt_browser_agent.go",
		"../../../internal/service/chatgpt_browser_agent_test.go",
		"../../../internal/service/chatgpt_web_content.go",
		"../../../internal/service/chatgpt_web_local_compat.go",
		"../../../internal/service/chatgpt_web_local_compat_test.go",
		"../../../internal/service/chatgpt_web_responses.go",
		"../../../internal/service/chatgpt_web_responses_test.go",
		"../../../internal/service/chatgpt_web_transport.go",
		"../../../internal/service/chatgpt_web_transport_test.go",
		"../../../internal/service/local_openai_cleanup.go",
		"../../../internal/service/local_openai_cleanup_test.go",
		"../../../internal/service/local_openai_file_capability_test.go",
	}
	diff, err := exec.Command("gofmt", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("gofmt: %v: %s", err, diff)
	}
	if len(diff) == 0 {
		return
	}
	var buf bytes.Buffer
	out := gzip.NewWriter(&buf)
	if _, err := out.Write(diff); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	t.Errorf("gofmt -d reported changes (gzip + base64): %s", base64.StdEncoding.EncodeToString(buf.Bytes()))
}
