package harness

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestLoopbackReplayBoundary(t *testing.T) {
	redirected := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected <- struct{}{} }))
	defer target.Close()
	called := make(chan string, 1)
	callback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called <- r.Host
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer callback.Close()
	addr := callback.Listener.Addr().String()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	capture := "https://accounts.google.com/o/oauth2/v2/auth?response_type=code&state=nonce&redirect_uri=" + url.QueryEscape("http://localhost:"+port+"/callback")
	b, err := capturedChallenge("gemini", capture)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"https://localhost:" + port + "/callback?state=nonce",
		"http://localhost.evil:" + port + "/callback?state=nonce",
		"http://169.254.169.254:" + port + "/callback?state=nonce",
		"http://[::1]:" + port + "/callback?state=nonce",
		"http://evil@localhost:" + port + "/callback?state=nonce",
		"http://localhost:0" + port + "/callback?state=nonce",
		"http://localhost:1/callback?state=nonce",
		"http://localhost/callback?state=nonce",
		"http://localhost:" + port + "/wrong?state=nonce",
		"http://localhost:" + port + "/callback?state=other",
		"http://localhost:" + port + "/callback?state=nonce#fragment",
	} {
		if _, err := b.request(context.Background(), raw); err == nil {
			t.Errorf("accepted callback %q", raw)
		}
	}
	req, err := b.request(context.Background(), "http://localhost:"+port+"/callback?state=nonce&code=example")
	if err != nil {
		t.Fatal(err)
	}
	if err := replayCallback(req); err != nil {
		t.Fatal(err)
	}
	select {
	case host := <-called:
		if host != addr {
			t.Errorf("callback Host = %q", host)
		}
	default:
		t.Fatal("the loopback listener did not receive the callback")
	}
	select {
	case <-redirected:
		t.Fatal("callback redirect was followed")
	default:
	}
}
