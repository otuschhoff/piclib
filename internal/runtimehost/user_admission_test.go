package runtimehost

import (
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/catalog"
)

func TestPrincipalMediaQueuesWithoutMonopolizingOtherUsers(t *testing.T) {
	h := &Host{}
	l := &listener{host: h}
	a := ownerSession{principal: catalog.Principal{ID: "2", Role: "viewer"}, revoked: make(chan struct{})}
	b := ownerSession{principal: catalog.Principal{ID: "3", Role: "viewer"}, revoked: make(chan struct{})}
	path := "/api/v1/media/files/1/preview"
	admit := func(session ownerSession) func() {
		t.Helper()
		_, done, ok := l.authorize(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil), session)
		if !ok {
			t.Fatal("media admission failed")
		}
		done = sync.OnceFunc(done)
		t.Cleanup(done)
		return done
	}
	first := admit(a)
	admit(a)
	queued := make(chan func(), 1)
	go func() {
		_, done, ok := l.authorize(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil), a)
		if !ok {
			queued <- nil
			return
		}
		queued <- done
	}()
	deadline := time.Now().Add(time.Second)
	for {
		h.admissionMu.Lock()
		active := h.admissions[a.principal.ID]
		h.admissionMu.Unlock()
		if active.reads == 3 {
			if len(active.media) != 2 {
				t.Fatal("media bound is not exactly two")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("third request did not reach bounded queue")
		}
		time.Sleep(time.Millisecond)
	}
	admit(b)
	select {
	case done := <-queued:
		if done != nil {
			done()
		}
		t.Fatal("third media request bypassed user admission")
	default:
	}
	first()
	select {
	case done := <-queued:
		if done == nil {
			t.Fatal("queued request was rejected")
		}
		done()
	case <-time.After(time.Second):
		t.Fatal("queued media request did not resume")
	}
}

func TestPrincipalThumbnailsDoNotSerializeOrStarveOrdinaryReads(t *testing.T) {
	h := &Host{}
	l := &listener{host: h}
	session := ownerSession{principal: catalog.Principal{ID: "2", Role: "viewer"}, revoked: make(chan struct{})}
	admit := func(path string) (func(), bool, int) {
		recorder := httptest.NewRecorder()
		_, done, ok := l.authorize(recorder, httptest.NewRequest("GET", path, nil), session)
		return done, ok, recorder.Code
	}
	for range 2 * catalog.MaxThumbnailWorkers {
		done, ok, status := admit("/api/v1/media/files/1/thumbnail")
		if !ok {
			t.Fatal("thumbnail policy serialized or rejected supported concurrency", status)
		}
		t.Cleanup(done)
	}
	if done, ok, status := admit("/api/v1/media/files/1/thumbnail"); ok {
		done()
		t.Fatal("thumbnail request cap was not enforced")
	} else if status != 429 {
		t.Fatal(status)
	}
	for range 12 {
		done, ok, status := admit("/api/v1/library/browse")
		if !ok {
			t.Fatal("thumbnail requests consumed browsing admission", status)
		}
		t.Cleanup(done)
	}
	if done, ok, status := admit("/api/v1/library/browse"); ok {
		done()
		t.Fatal("ordinary request bound was lost")
	} else if status != 429 {
		t.Fatal(status)
	}
}

func TestPrincipalReadOnlyPlansHaveSeparateAdmission(t *testing.T) {
	l := &listener{host: &Host{}}
	a := ownerSession{principal: catalog.Principal{ID: "2", Role: "viewer"}, revoked: make(chan struct{})}
	b := ownerSession{principal: catalog.Principal{ID: "3", Role: "viewer"}, revoked: make(chan struct{})}
	request := func(session ownerSession) (func(), bool, int) {
		recorder := httptest.NewRecorder()
		_, done, ok := l.authorize(recorder, httptest.NewRequest("POST", "/api/v1/organization/preview", nil), session)
		return done, ok, recorder.Code
	}
	done, ok, _ := request(a)
	if !ok {
		t.Fatal("first plan denied")
	}
	defer done()
	if extra, ok, status := request(a); ok {
		extra()
		t.Fatal("one user occupied both plan slots")
	} else if status != 429 {
		t.Fatal(status)
	}
	other, ok, _ := request(b)
	if !ok {
		t.Fatal("one user's preview blocked another user's admission")
	}
	other()
}
