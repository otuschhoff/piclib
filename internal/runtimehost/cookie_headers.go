package runtimehost

import (
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
)

const requestHeaderLimit = 16 << 10
const cookieRecoveryHeaderLimit = 64 << 10

func listenerCookieName(root string, desktop bool) string {
	role := "browser"
	if desktop {
		role = "desktop"
	}
	hash := sha256.Sum256([]byte(root))
	return fmt.Sprintf("piclib_%s_%x", role, hash[:16])
}

func legacyCookieName(name string) bool {
	name = strings.TrimPrefix(name, "__Host-")
	if !strings.HasPrefix(name, "piclib_") || len(name) != 50 {
		return false
	}
	for _, ch := range name[7:] {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

func recoverCookieHeaders(w http.ResponseWriter, r *http.Request) bool {
	size := len(r.Method) + len(r.RequestURI) + len(r.Proto) + len(r.Host) + 14
	for name, values := range r.Header {
		for _, value := range values {
			size += len(name) + len(value) + 4
		}
	}
	if size <= requestHeaderLimit {
		return false
	}
	removed := 0
	for _, cookie := range r.Cookies() {
		if removed == 128 {
			break
		}
		if !legacyCookieName(cookie.Name) {
			continue
		}
		http.SetCookie(w, &http.Cookie{Name: cookie.Name, Path: "/", MaxAge: -1, HttpOnly: true, Secure: strings.HasPrefix(cookie.Name, "__Host-"), SameSite: http.SameSiteStrictMode})
		removed++
	}
	if removed > 0 {
		slog.Warn("clearing legacy Piclib cookie buildup", "cookies", removed)
		if r.Method == "GET" && !strings.HasPrefix(r.URL.Path, "/api/") {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return true
		}
		problem(w, 431, "Legacy Piclib session cookies cleared; reload and sign in again")
		return true
	}
	problem(w, 431, "Request headers exceed 16 KiB")
	return true
}
