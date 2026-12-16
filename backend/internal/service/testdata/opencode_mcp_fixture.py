"""Loopback-free stdio MCP peer for the opt-in OpenCode client test."""
import json
import os
import sys

for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    response = {"jsonrpc": "2.0", "id": request["id"]}
    method = request["method"]
    if method == "initialize":
        response["result"] = {
            "protocolVersion": "2025-11-25",
            "serverInfo": {"name": "fixture", "version": "1"},
            "capabilities": {"tools": {}},
        }
    elif method == "tools/list":
        response["result"] = {"tools": [{
            "name": "lookup",
            "description": "Retrieve the fixture value",
            "inputSchema": {"type": "object", "properties": {"key": {"type": "string"}},
                            "required": ["key"], "additionalProperties": False},
        }]}
    elif method == "tools/call" and request["params"]["name"] == "lookup" and request["params"]["arguments"] == {"key": "fixture"}:
        response["result"] = {"content": [{"type": "text", "text": os.environ["FIXTURE_RESULT"]}]}
    else:
        response["error"] = {"code": -32601, "message": "Unsupported fixture request"}
    print(json.dumps(response), flush=True)
