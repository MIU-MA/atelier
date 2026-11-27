package notify

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPayloadAndNetworkIsolation(t *testing.T) {
	if err := validate("wecom", Config{URL: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test"}); err != nil {
		t.Fatal(err)
	}
	if err := validate("feishu", Config{URL: "https://open.feishu.cn@site.test/open-apis/bot/v2/hook/test"}); err == nil {
		t.Fatal("accepted foreign host")
	}
	for _, addr := range []string{"127.0.0.1", "::1", "::ffff:169.254.169.254", "192.168.1.1", "100.100.100.200", "fe80::1", "fd00::1", "2002:7f00:1::1"} {
		if public(netip.MustParseAddr(addr)) {
			t.Fatal("accepted non-public address", addr)
		}
	}
	if !public(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public DNS was denied")
	}
	for id, field := range map[string]string{"feishu": "sign", "wecom": "markdown", "bark": "sound"} {
		encoded, _ := json.Marshal(payload(id, Config{Sign: "key", Sound: "alarm"}, "test", "https://example.test", time.Unix(1000, 0)))
		if !strings.Contains(string(encoded), field) || strings.Contains(string(encoded), `"key"`) {
			t.Fatal(string(encoded))
		}
	}
}
