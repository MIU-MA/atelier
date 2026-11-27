package acp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRPCInterleavesRequests(t *testing.T) {
	in := `{"jsonrpc":"2.0","method":"session/update","params":{}}
{"jsonrpc":"2.0","id":"agent","method":"session/request_permission","params":{}}
{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}
`
	var out bytes.Buffer
	c := New(bufio.NewScanner(strings.NewReader(in)), &out)
	c.Notify = func(method string, _ json.RawMessage) error {
		if method != "session/update" {
			t.Fatal(method)
		}
		return nil
	}
	c.Request = func(method string, _ json.RawMessage) (any, error) {
		if method != "session/request_permission" {
			t.Fatal(method)
		}
		return map[string]bool{"allowed": false}, nil
	}
	var result map[string]any
	if err := c.Call("session/prompt", map[string]any{}, &result); err != nil || result["stopReason"] != "end_turn" {
		t.Fatal(result, err)
	}
	if !strings.Contains(out.String(), `"id":"agent"`) {
		t.Fatal(out.String())
	}
}
