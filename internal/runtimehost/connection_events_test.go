package runtimehost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/sessions"
	"github.com/otuschhoff/piclib/internal/catalog"
)

type connectionEventWriter struct {
	*httptest.ResponseRecorder
	frames chan string
	offset int
}

func newConnectionEventWriter() *connectionEventWriter {
	return &connectionEventWriter{ResponseRecorder: httptest.NewRecorder(), frames: make(chan string, 64)}
}
func (w *connectionEventWriter) SetWriteDeadline(time.Time) error { return nil }
func (w *connectionEventWriter) Flush() {
	data := w.Body.String()
	w.frames <- data[w.offset:]
	w.offset = len(data)
}

func connectionEventFixture(t *testing.T, visitor bool) (*Host, *listener, *http.Request) {
	t.Helper()
	h := &Host{store: &catalog.Store{}, subscribers: make(map[chan struct{}]struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	l := &listener{host: h, ctx: ctx, cancel: cancel, url: "http://photos.test", cookie: "test",
		cookies: sessions.NewCookieStore([]byte("connection-event-test-key-32bytes"))}
	v := &visitorRequest{id: "request", name: "Alex", origin: l.url, binding: AccessVerifier("binding"),
		listener: l, status: "pending", pin: "PIN-SECRET", role: "editor", expires: h.now().Add(2 * time.Minute)}
	c := &connectionRequest{id: "request", label: "PRIVATE-LABEL", origin: l.url, binding: AccessVerifier("binding"),
		listener: l, status: "pending", choices: []string{"14", "39", "72"}, correct: "CORRECT-SECRET", expires: v.expires}
	h.visitors, h.enrollments = map[string]*visitorRequest{v.id: v}, map[string]*connectionRequest{c.id: c}
	kind, suffix := "enrollment", "-request"
	if visitor {
		kind, suffix = "visitor", "-visitor"
	}
	r := httptest.NewRequest("GET", l.url+"/api/v1/"+kind+"/events?id=request", nil)
	r.Header.Set("Origin", l.url)
	cookie := sessions.NewSession(l.cookies, l.cookie+suffix)
	cookie.Values["binding"] = "binding"
	cookie.Options = &sessions.Options{Path: "/", MaxAge: 300, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	recorder := httptest.NewRecorder()
	if err := cookie.Save(r, recorder); err != nil {
		t.Fatal(err)
	}
	r.AddCookie(recorder.Result().Cookies()[0])
	return h, l, r
}

func eventState(t *testing.T, frame string) map[string]any {
	t.Helper()
	if !strings.HasPrefix(frame, "event: connection\ndata: ") || !strings.HasSuffix(frame, "\n\n") {
		t.Fatalf("invalid state frame: %q", frame)
	}
	for _, private := range []string{"PIN-SECRET", "CORRECT-SECRET", "PRIVATE-LABEL", "binding", "principal", "role", "origin"} {
		if strings.Contains(frame, private) {
			t.Fatalf("private request data disclosed: %s", frame)
		}
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(frame, "event: connection\ndata: "), "\n\n")), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestConnectionEventsAuthorization(t *testing.T) {
	for _, visitor := range []bool{false, true} {
		kind := map[bool]string{true: "visitor", false: "enrollment"}[visitor]
		for _, mode := range []string{"bound", "alias-origin", "no-origin-header", "no-cookie", "tampered-cookie", "other-request", "other-listener", "other-origin", "stored-origin", "cross-site", "post", "extra-query", "duplicate-id", "invalid-query", "no-id", "desktop", "no-store", "shutdown"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				h, l, r := connectionEventFixture(t, visitor)
				h.visitors["request"].status, h.enrollments["request"].status = "rejected", "rejected"
				want := 403
				switch mode {
				case "bound":
					want = 200
				case "alias-origin":
					origin := "http://photos-alias.test"
					r.Host = "photos-alias.test"
					r.Header.Set("Origin", origin)
					l.origins = map[string]string{r.Host: origin}
					h.visitors["request"].origin, h.enrollments["request"].origin = origin, origin
					want = 200
				case "no-origin-header":
					r.Header.Del("Origin")
					want = 200
				case "no-cookie":
					r.Header.Del("Cookie")
				case "tampered-cookie":
					r.Header.Set("Cookie", "test-visitor=invalid; test-request=invalid")
				case "other-request":
					r.URL.RawQuery = "id=other"
				case "other-listener":
					h.visitors["request"].listener, h.enrollments["request"].listener = &listener{}, &listener{}
				case "other-origin":
					r.Header.Set("Origin", "http://attacker.test")
				case "stored-origin":
					h.visitors["request"].origin, h.enrollments["request"].origin = "http://other.test", "http://other.test"
				case "cross-site":
					r.Header.Set("Sec-Fetch-Site", "cross-site")
				case "post":
					r.Method, want = "POST", 400
				case "extra-query":
					r.URL.RawQuery, want = "id=request&pin=1234", 400
				case "duplicate-id":
					r.URL.RawQuery, want = "id=request&id=request", 400
				case "invalid-query":
					r.URL.RawQuery, want = "id=request&%xx=ignored", 400
				case "no-id":
					r.URL.RawQuery, want = "", 400
				case "desktop":
					l.desktop, want = true, 404
				case "no-store":
					h.store, want = nil, 404
				case "shutdown":
					l.cancel()
					want = 404
				}
				w := newConnectionEventWriter()
				if !l.connectionEvents(w, r) || w.Code != want {
					t.Fatalf("handled route status %d, want %d: %s", w.Code, want, w.Body.String())
				}
				if len(w.Result().Cookies()) != 0 {
					t.Fatal("GET issued an authentication or binding cookie")
				}
				if want == 200 {
					value := eventState(t, <-w.frames)
					if value["status"] != "rejected" || w.Header().Get("Cache-Control") != "no-store" {
						t.Fatal(value, w.Header())
					}
				}
			})
		}
	}
	_, l, r := connectionEventFixture(t, true)
	r.URL.Path = "/api/v1/unrelated"
	if l.connectionEvents(httptest.NewRecorder(), r) {
		t.Fatal("intercepted unrelated route")
	}
}

func TestConnectionEventsTransitionsReconnectAndTerminal(t *testing.T) {
	for _, visitor := range []bool{false, true} {
		t.Run(map[bool]string{true: "visitor", false: "enrollment"}[visitor], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, l, r := connectionEventFixture(t, visitor)
				ctx, cancel := context.WithCancel(r.Context())
				w := newConnectionEventWriter()
				done := make(chan struct{})
				go func() { l.connectionEvents(w, r.WithContext(ctx)); close(done) }()
				if eventState(t, <-w.frames)["status"] != "pending" {
					t.Fatal("initial state was not authoritative")
				}
				h.enrollmentMu.Lock()
				if visitor {
					h.visitors["request"].status = "approved"
					h.publishVisitor(h.visitors["request"])
				} else {
					h.enrollments["request"].status = "approved"
					h.publishConnection(h.enrollments["request"])
				}
				h.enrollmentMu.Unlock()
				if eventState(t, <-w.frames)["status"] != "approved" {
					t.Fatal("approval was not delivered")
				}
				cancel()
				<-done
				h.enrollmentMu.Lock()
				if len(h.visitors["request"].subscribers)+len(h.enrollments["request"].subscribers) != 0 {
					t.Fatal("cancelled subscriber leaked")
				}
				h.enrollmentMu.Unlock()
				w = newConnectionEventWriter()
				done = make(chan struct{})
				go func() { l.connectionEvents(w, r); close(done) }()
				if eventState(t, <-w.frames)["status"] != "approved" {
					t.Fatal("reconnect did not replay latest state")
				}
				h.cancelConnections(&listener{desktop: true})
				if eventState(t, <-w.frames)["status"] != "cancelled" {
					t.Fatal("desktop shutdown did not cancel outstanding request")
				}
				<-done
			})
		})
	}
}

func TestConnectionEventsTerminalReconnectNeverIssuesSession(t *testing.T) {
	for _, status := range []string{"authenticated", "consumed", "rejected", "expired", "wrong", "locked", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			visitor := status == "authenticated" || status == "locked"
			h, l, r := connectionEventFixture(t, visitor)
			h.visitors["request"].status, h.enrollments["request"].status = status, status
			w := newConnectionEventWriter()
			l.connectionEvents(w, r)
			if eventState(t, <-w.frames)["status"] != status || len(w.Result().Cookies()) != 0 || len(l.sessions) != 0 {
				t.Fatal("terminal reconnect changed state or issued credentials")
			}
			if len(h.visitors["request"].subscribers)+len(h.enrollments["request"].subscribers) != 0 {
				t.Fatal("terminal reconnect leaked a subscriber")
			}
		})
	}
}

func TestConnectionEventsInitialExpiredSnapshot(t *testing.T) {
	for _, visitor := range []bool{false, true} {
		t.Run(map[bool]string{true: "visitor", false: "enrollment"}[visitor], func(t *testing.T) {
			h, l, r := connectionEventFixture(t, visitor)
			h.visitors["request"].expires, h.enrollments["request"].expires = h.now().Add(-time.Minute), h.now().Add(-time.Minute)
			w := newConnectionEventWriter()
			l.connectionEvents(w, r)
			if eventState(t, <-w.frames)["status"] != "expired" || len(w.frames) != 0 || h.revision == 0 {
				t.Fatal("expired initial snapshot did not terminate and notify owners")
			}
		})
	}
}

func TestConnectionEventsPOSTTransitionWiring(t *testing.T) {
	for _, mode := range []string{"visitor-approve", "visitor-reject", "visitor-cancel", "visitor-revoke", "visitor-wrong-pin", "visitor-lockout", "enrollment-wrong-answer", "enrollment-reject"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				visitor := strings.HasPrefix(mode, "visitor")
				h, l, streamRequest := connectionEventFixture(t, visitor)
				ownerNotify := make(chan struct{}, 1)
				h.subscribers[ownerNotify] = struct{}{}
				ctx, cancel := context.WithCancel(streamRequest.Context())
				defer cancel()
				w := newConnectionEventWriter()
				done := make(chan struct{})
				go func() { l.connectionEvents(w, streamRequest.WithContext(ctx)); close(done) }()
				eventState(t, <-w.frames)
				post := func(path, body string) *http.Request {
					r := httptest.NewRequest("POST", l.url+"/api/v1/"+path, strings.NewReader(body))
					r.Header.Set("Origin", l.url)
					r.Header.Set("Content-Type", "application/json")
					for _, cookie := range streamRequest.Cookies() {
						r.AddCookie(cookie)
					}
					return r
				}
				response := httptest.NewRecorder()
				want, status := 200, "rejected"
				switch mode {
				case "visitor-approve":
					l.visitorAdmin(response, post("visitor/decision", `{"id":"request","approve":true,"role":"viewer"}`), ownerSession{})
					status = "approved"
				case "visitor-reject":
					l.visitorAdmin(response, post("visitor/decision", `{"id":"request","approve":false}`), ownerSession{})
				case "visitor-cancel":
					l.visitorPublic(response, post("visitor/cancel", `{"id":"request"}`))
					status = "cancelled"
				case "visitor-revoke":
					h.cancelVisitors()
					status = "cancelled"
				case "visitor-wrong-pin", "visitor-lockout":
					h.enrollmentMu.Lock()
					h.visitors["request"].status = "approved"
					if mode == "visitor-lockout" {
						h.visitors["request"].attempts = 2
					}
					h.enrollmentMu.Unlock()
					l.visitorPublic(response, post("visitor/answer", `{"id":"request","pin":"0000"}`))
					status = "approved"
					if mode == "visitor-lockout" {
						status = "locked"
					}
				case "enrollment-wrong-answer":
					l.enrollmentRequest(response, post("enrollment/answer", `{"id":"request","number":"wrong"}`))
					want, status = 401, "wrong"
				case "enrollment-reject":
					desktop := &listener{host: h, desktop: true}
					desktop.desktopConnections(response, post("desktop/connections/decide", `{"id":"request","approve":false}`))
				}
				if response.Code != want {
					t.Fatal(response.Code, response.Body.String())
				}
				value := eventState(t, <-w.frames)
				if value["status"] != status {
					t.Fatal(value)
				}
				if mode == "visitor-wrong-pin" && value["attemptsRemaining"] != float64(2) {
					t.Fatal("PIN attempt transition was lost", value)
				}
				if mode == "visitor-lockout" && value["attemptsRemaining"] != float64(0) {
					t.Fatal("PIN lockout transition was lost", value)
				}
				if h.revision == 0 {
					t.Fatal("POST transition did not notify owners")
				}
				select {
				case <-ownerNotify:
				default:
					t.Fatal("owner subscriber was not notified of " + mode)
				}
				cancel()
				<-done
			})
		})
	}
}

func TestConnectionEventsHeartbeatExpiryAndShutdown(t *testing.T) {
	for _, visitor := range []bool{false, true} {
		for _, mode := range []string{"expiry", "shutdown", "cancel"} {
			t.Run(map[bool]string{true: "visitor", false: "enrollment"}[visitor]+"/"+mode, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					h, l, r := connectionEventFixture(t, visitor)
					ctx, cancel := context.WithCancel(r.Context())
					defer cancel()
					w := newConnectionEventWriter()
					done := make(chan struct{})
					go func() { l.connectionEvents(w, r.WithContext(ctx)); close(done) }()
					eventState(t, <-w.frames)
					time.Sleep(15 * time.Second)
					synctest.Wait()
					if frame := <-w.frames; frame != ": heartbeat\n\n" {
						t.Fatalf("heartbeat was not a comment: %q", frame)
					}
					switch mode {
					case "expiry":
						time.Sleep(105 * time.Second)
						synctest.Wait()
						<-done
						found := false
						for len(w.frames) != 0 {
							frame := <-w.frames
							if strings.HasPrefix(frame, "event:") {
								found = eventState(t, frame)["status"] == "expired"
							}
						}
						if !found {
							t.Fatal("deadline did not deliver terminal expiry")
						}
						if h.revision == 0 {
							t.Fatal("expiry did not notify owners")
						}
					case "shutdown":
						l.cancel()
						<-done
					case "cancel":
						cancel()
						<-done
					}
					if len(h.visitors["request"].subscribers)+len(h.enrollments["request"].subscribers) != 0 {
						t.Fatal("subscriber leaked on handler exit")
					}
				})
			})
		}
	}
}

func TestConnectionEventsBoundedSubscribersAndCoalescedTransitions(t *testing.T) {
	for _, visitor := range []bool{false, true} {
		t.Run(map[bool]string{true: "visitor", false: "enrollment"}[visitor], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, l, r := connectionEventFixture(t, visitor)
				ctx, cancel := context.WithCancel(r.Context())
				var done []chan struct{}
				for range 2 {
					w := newConnectionEventWriter()
					ended := make(chan struct{})
					done = append(done, ended)
					go func() { l.connectionEvents(w, r.Clone(ctx)); close(ended) }()
					eventState(t, <-w.frames)
				}
				w := newConnectionEventWriter()
				if !l.connectionEvents(w, r.Clone(ctx)) || w.Code != 429 {
					t.Fatal("unbounded subscribers", w.Code)
				}
				h.enrollmentMu.Lock()
				for range 100 {
					if visitor {
						h.visitors["request"].status = "approved"
						h.publishVisitor(h.visitors["request"])
					} else {
						h.enrollments["request"].status = "approved"
						h.publishConnection(h.enrollments["request"])
					}
				}
				h.enrollmentMu.Unlock()
				synctest.Wait()
				cancel()
				for _, ended := range done {
					<-ended
				}
				if len(h.visitors["request"].subscribers)+len(h.enrollments["request"].subscribers) != 0 {
					t.Fatal("subscribers leaked")
				}
			})
		})
	}
}

func TestConnectionRequestTerminalStateStopsDeadline(t *testing.T) {
	for _, visitor := range []bool{false, true} {
		t.Run(map[bool]string{true: "visitor", false: "enrollment"}[visitor], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, l, r := connectionEventFixture(t, visitor)
				h.enrollmentMu.Lock()
				if visitor {
					h.visitorDeadline(h.visitors["request"])
					h.visitors["request"].status = "authenticated"
					h.publishVisitor(h.visitors["request"])
				} else {
					h.connectionDeadline(h.enrollments["request"])
					h.enrollments["request"].status = "consumed"
					h.publishConnection(h.enrollments["request"])
				}
				h.enrollmentMu.Unlock()
				time.Sleep(3 * time.Minute)
				synctest.Wait()
				w := newConnectionEventWriter()
				l.connectionEvents(w, r)
				want := map[bool]string{true: "authenticated", false: "consumed"}[visitor]
				if eventState(t, <-w.frames)["status"] != want || h.revision != 0 {
					t.Fatal("deadline revived or expired a terminal request")
				}
			})
		})
	}
}

type blockingConnectionEventWriter struct {
	*connectionEventWriter
	entered, release chan struct{}
	blocked          bool
}

func (w *blockingConnectionEventWriter) Write(data []byte) (int, error) {
	if !w.blocked {
		w.blocked = true
		close(w.entered)
		<-w.release
	}
	return w.ResponseRecorder.Write(data)
}

func TestConnectionEventsNeverWritesUnderEnrollmentLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, l, r := connectionEventFixture(t, true)
		w := &blockingConnectionEventWriter{connectionEventWriter: newConnectionEventWriter(), entered: make(chan struct{}), release: make(chan struct{})}
		done := make(chan struct{})
		go func() { l.connectionEvents(w, r); close(done) }()
		<-w.entered
		h.enrollmentMu.Lock()
		h.visitors["request"].status = "rejected"
		h.publishVisitor(h.visitors["request"])
		h.enrollmentMu.Unlock()
		close(w.release)
		eventState(t, <-w.frames)
		if eventState(t, <-w.frames)["status"] != "rejected" {
			t.Fatal("slow stream lost a transition")
		}
		<-done
	})
}

func TestConnectionPOSTNotificationsReleaseEnrollmentBeforeHostLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, l, streamRequest := connectionEventFixture(t, true)
		r := httptest.NewRequest("POST", l.url+"/api/v1/visitor/cancel", strings.NewReader(`{"id":"request"}`))
		r.Header.Set("Origin", l.url)
		r.Header.Set("Content-Type", "application/json")
		for _, cookie := range streamRequest.Cookies() {
			r.AddCookie(cookie)
		}
		w := &blockingConnectionEventWriter{connectionEventWriter: newConnectionEventWriter(), entered: make(chan struct{}), release: make(chan struct{})}
		h.mu.Lock()
		done := make(chan struct{})
		go func() { l.visitorPublic(w, r); close(done) }()
		// The response is prepared under enrollmentMu. Keep h.mu locked while
		// the handler finishes, so an invalidation cannot conceal lock inversion.
		<-w.entered
		close(w.release)
		h.enrollmentMu.Lock()
		if h.visitors["request"].status != "cancelled" {
			t.Fatal("cancellation was not applied")
		}
		h.enrollmentMu.Unlock()
		h.mu.Unlock()
		<-done
	})
}

func TestConnectionRequestDeadlineNotifiesOwnersWithoutStream(t *testing.T) {
	for _, visitor := range []bool{false, true} {
		t.Run(map[bool]string{true: "visitor", false: "enrollment"}[visitor], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, _, _ := connectionEventFixture(t, visitor)
				notify := make(chan struct{}, 1)
				h.subscribers[notify] = struct{}{}
				h.enrollmentMu.Lock()
				if visitor {
					h.visitorDeadline(h.visitors["request"])
				} else {
					h.connectionDeadline(h.enrollments["request"])
				}
				h.enrollmentMu.Unlock()
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				select {
				case <-notify:
				default:
					t.Fatal("owner did not receive expiry invalidation")
				}
				if visitor && h.visitors["request"].status != "expired" || !visitor && h.enrollments["request"].status != "expired" {
					t.Fatal("deadline did not expire the request")
				}
			})
		})
	}
}
