package runtimehost

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestListenerCookieNamesAreStableIsolatedAndDesktopIsSessionOnly(t *testing.T) {
	if listenerCookieName("/one", true) != listenerCookieName("/one", true) || listenerCookieName("/one", true) == listenerCookieName("/one", false) || listenerCookieName("/one", true) == listenerCookieName("/two", true) {
		t.Fatal("cookie names not stable/library-and-role isolated")
	}
	h, _, client := productionHost(t)
	uri, err := url.Parse(client.base)
	if err != nil {
		t.Fatal(err)
	}
	cookies := client.client.Jar.Cookies(uri)
	if len(cookies) != 1 || cookies[0].Name != listenerCookieName(h.root, true) {
		t.Fatalf("desktop cookie name: %+v", cookies)
	}
	other := clientFor(t, client.base)
	h.desktop.mu.Lock()
	h.desktop.code = secret()
	code := h.desktop.code
	h.desktop.mu.Unlock()
	response := other.call("POST", "/api/v1/session/bootstrap", fmt.Sprintf(`{"code":%q}`, code), 200)
	defer response.Body.Close()
	if len(response.Cookies()) != 1 || response.Cookies()[0].MaxAge != 0 || !response.Cookies()[0].Expires.IsZero() {
		t.Fatalf("desktop cookie persists beyond app session: %+v", response.Cookies())
	}
}

func TestOversizedLegacyCookieRecoveryRetainsHeaderBudgetAndOtherCookies(t *testing.T) {
	h, _, client := productionHost(t)
	request, err := http.NewRequest("GET", client.base+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: "unrelated_local_app", Value: strings.Repeat("x", 100)})
	for i := range 90 {
		request.AddCookie(&http.Cookie{Name: fmt.Sprintf("piclib_%043d", i), Value: strings.Repeat("x", 250)})
	}
	direct := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := direct.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 303 || response.Header.Get("Location") != "/" || len(response.Cookies()) != 90 {
		t.Fatalf("legacy recovery: status=%d expired=%d", response.StatusCode, len(response.Cookies()))
	}
	for _, cookie := range response.Cookies() {
		if !legacyCookieName(cookie.Name) || cookie.MaxAge != -1 {
			t.Fatalf("unrelated/current cookie cleared: %+v", cookie)
		}
	}
	request, err = http.NewRequest("GET", client.base+"/api/v1/library", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Oversized", strings.Repeat("x", 20<<10))
	response, err = direct.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 431 || len(response.Cookies()) != 0 {
		t.Fatalf("ordinary header budget bypassed: %d", response.StatusCode)
	}
	request.Header.Set("Origin", "http://untrusted.invalid")
	response, err = direct.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatalf("header recovery preceded origin validation: %d", response.StatusCode)
	}
	if legacyCookieName(listenerCookieName(h.root, true)) || legacyCookieName(listenerCookieName(h.root, false)) {
		t.Fatal("current cookie treated as legacy")
	}
}
