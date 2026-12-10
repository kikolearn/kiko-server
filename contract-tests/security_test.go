package contract

// Security behaviour of the web pages (found in the 10 Dec 2026 review). More belongs here:
// see the "Tests: security regression tests" issue.

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func page(t *testing.T, path string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", serverURL+path, nil)
	req.Header.Set("X-Forwarded-For", addressFor(t))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(raw)
}

// Pages may only run scripts from this server (a second line of defence against HTML in names).
func TestPagesHaveAContentSecurityPolicy(t *testing.T) {
	fresh(t)
	_, header, _ := page(t, "/play")
	csp := header.Get("Content-Security-Policy")
	contains(t, "scripts", csp, "script-src 'self'")
	contains(t, "framing", csp, "frame-ancestors 'none'")
}

// After signing in, a teacher is only ever sent to a page on this server. Browsers drop tabs and
// line breaks from an address, so "/<tab>/evil.example" would otherwise mean "//evil.example".
func TestSignInNeverSendsYouToAnotherSite(t *testing.T) {
	fresh(t)
	for _, next := range []string{"//evil.example", "/\t/evil.example", "/\n/evil.example", "/\\evil.example", "https://evil.example"} {
		_, _, body := page(t, "/teach/sign-in?next="+url.QueryEscape(next))
		if strings.Contains(body, "evil.example") {
			t.Errorf("next=%q is kept on the sign-in page", next)
		}
	}
	_, _, body := page(t, "/teach/sign-in?next="+url.QueryEscape("/quiz/abc"))
	contains(t, "a path on this server is kept", body, `value="/quiz/abc"`)
}
