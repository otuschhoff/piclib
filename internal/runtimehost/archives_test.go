package runtimehost

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/operations"
	"github.com/otuschhoff/piclib/internal/source"
	"github.com/otuschhoff/piclib/internal/storage"
)

var archiveTestNumber atomic.Uint64

func archiveTestDirectory(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf(".archive-test-%d-%d", os.Getpid(), archiveTestNumber.Add(1))
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	absolute, err := filepath.Abs(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(absolute); err != nil {
			t.Error(err)
		}
	})
	return absolute
}

func archiveTestHost(t *testing.T) (*listener, ownerSession) {
	t.Helper()
	root := archiveTestDirectory(t)
	store, err := catalog.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	h := New(nil, root, "", false)
	h.store = store
	t.Cleanup(func() { h.store.Close() })
	p, err := store.Principal(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	return &listener{host: h}, ownerSession{principal: p, expires: time.Now().Add(time.Hour), revoked: make(chan struct{})}
}

func archiveOwnerContext(s ownerSession) context.Context {
	return catalog.WithAuthority(context.Background(), catalog.Authority{Principal: s.principal, Capability: catalog.AdminLibrary, Action: "test archive"})
}

func archiveCall(t *testing.T, l *listener, s ownerSession, method, url, kind string, body io.Reader, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, url, body)
	if kind == "" {
		kind = "application/json"
	}
	r.Header.Set("Content-Type", kind)
	w := httptest.NewRecorder()
	l.archivesRequest(w, r, s)
	if w.Code != want {
		t.Fatalf("%s %s: status=%d want=%d body=%s", method, url, w.Code, want, w.Body.String())
	}
	return w
}

func archiveCommand(t *testing.T, l *listener, s ownerSession, method, url, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	return archiveCall(t, l, s, method, url, "", strings.NewReader(body), want)
}

func archiveDecode(t *testing.T, w *httptest.ResponseRecorder) ArchiveDTO {
	t.Helper()
	var out ArchiveDTO
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err, w.Body.String())
	}
	return out
}

func archiveStart(t *testing.T, l *listener, s ownerSession, expected int) ArchiveDTO {
	t.Helper()
	id := uuid.NewString()
	return archiveDecode(t, archiveCommand(t, l, s, "POST", "/api/v1/archives/start",
		fmt.Sprintf(`{"id":%q,"expectedParts":%d,"confirmed":true}`, id, expected), 200))
}

func archiveZIP(t *testing.T, name, data string, method uint16) []byte {
	t.Helper()
	var b bytes.Buffer
	writer := zip.NewWriter(&b)
	file, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: method})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(file, data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type archiveUploadField struct {
	name, filename string
	data           []byte
}

func archiveUpload(t *testing.T, l *listener, s ownerSession, id string, fields []archiveUploadField, want int) ArchiveDTO {
	t.Helper()
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	for _, field := range fields {
		file, err := writer.CreateFormFile(field.name, field.filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(field.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archiveDecode(t, archiveCall(t, l, s, "POST", "/api/v1/archives/"+id+"/parts", writer.FormDataContentType(), &b, want))
}

func TestArchivesMultipartRestartReadyIdentityAndDiscard(t *testing.T) {
	l, session := archiveTestHost(t)
	a := archiveStart(t, l, session, 2)
	if a.State != "incomplete" || a.Error != "missing_parts" || a.RootID != "" {
		t.Fatal(a)
	}
	first := archiveZIP(t, "Takeout/photos/a.jpg", "first", zip.Deflate)
	second := archiveZIP(t, "Takeout/photos/b.jpg", "second", zip.Store)
	a = archiveUpload(t, l, session, a.ID, []archiveUploadField{{"part-2", "../../ignored.zip", second}}, 200)
	if a.State != "incomplete" || len(a.Parts) != 1 || a.Parts[0].Number != 2 {
		t.Fatal(a)
	}
	incomplete := archiveDecode(t, archiveCommand(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/extract", `{"confirmed":true}`, 409))
	if incomplete.State != "incomplete" || incomplete.RootID != "" || incomplete.ManifestSHA256 != "" {
		t.Fatal(incomplete)
	}
	if err := l.host.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := catalog.Open(context.Background(), l.host.root)
	if err != nil {
		t.Fatal(err)
	}
	l.host.store = reopened
	a = archiveDecode(t, archiveCommand(t, l, session, "GET", "/api/v1/archives/"+a.ID, "", 200))
	if a.State != "incomplete" || len(a.Parts) != 1 {
		t.Fatal("restart lost incomplete journal", a)
	}
	a = archiveUpload(t, l, session, a.ID, []archiveUploadField{{"part-1", "one.zip", first}}, 200)
	if a.State != "uploaded" || a.RootID != "" || a.ManifestSHA256 != "" {
		t.Fatal(a)
	}
	a = archiveDecode(t, archiveCommand(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/extract", `{"confirmed":true}`, 200))
	if a.State != "ready" || a.RootID == "" || a.ManifestSHA256 == "" || a.ExpandedBytes != "11" || len(a.Entries) != 2 {
		t.Fatal(a)
	}
	ctx := archiveOwnerContext(session)
	grant, err := l.host.store.ArchiveReadyRoot(ctx, a.ID)
	if err != nil || string(grant.ID) != a.RootID || grant.Kind != "reference" || !grant.Active {
		t.Fatal(grant, err)
	}
	if _, err := source.Authorize(grant.Source.Path, l.host.root); err == nil {
		t.Fatal("private archive was ordinarily user-authorizable")
	}
	private, err := source.PrivateRoot(grant.Source.Path)
	if err != nil || private.Identity != grant.Source.Identity {
		t.Fatal("extraction root identity mismatch", err)
	}
	content, err := os.ReadFile(filepath.Join(grant.Source.Path, "Takeout/photos/a.jpg"))
	if err != nil || string(content) != "first" {
		t.Fatal(string(content), err)
	}
	if staged, err := l.host.store.ArchiveRoot(ctx, grant.ID); err != nil || !staged {
		t.Fatal(staged, err)
	}
	if err := l.host.store.ConfigureRoot(ctx, grant.ID, grant.Revision, "managed", true); !errors.Is(err, catalog.ErrArchiveStage) {
		t.Fatal("private stage became managed", err)
	}
	if err := l.host.store.SetWriteAuthority(ctx, grant.ID, grant.Revision, true); err == nil {
		t.Fatal("private stage received write authority")
	}
	if err := l.host.store.Close(); err != nil {
		t.Fatal(err)
	}
	l.host.store, err = catalog.Open(context.Background(), l.host.root)
	if err != nil {
		t.Fatal(err)
	}
	restarted := archiveDecode(t, archiveCommand(t, l, session, "GET", "/api/v1/archives/"+a.ID, "", 200))
	if restarted.State != "ready" || restarted.RootID != a.RootID || restarted.ManifestSHA256 != a.ManifestSHA256 {
		t.Fatal("verified ready evidence did not survive restart", restarted)
	}
	if current, err := l.host.store.ArchiveReadyRoot(ctx, a.ID); err != nil || current.Source.Identity != grant.Source.Identity {
		t.Fatal("restart changed owned stage identity", current, err)
	}
	a = archiveDecode(t, archiveCommand(t, l, session, "DELETE", "/api/v1/archives/"+a.ID, `{"confirmed":true}`, 200))
	if a.State != "discarded" || a.RootID != "" || a.ManifestSHA256 != "" {
		t.Fatal(a)
	}
	if _, err := os.Lstat(filepath.Dir(grant.Source.Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("owned stage not removed", err)
	}
	current, err := l.host.store.AuthorizedRoot(context.Background(), grant.ID)
	if err != nil || current.Active || current.Revision <= grant.Revision {
		t.Fatal("discard did not fence the old grant", current, err)
	}
	engine := &operations.Engine{Store: l.host.store}
	if _, err := engine.Source(context.Background(), catalog.OperationFile{SourceRoot: &grant.ID, SourceRevision: grant.Revision}); !errors.Is(err, catalog.ErrConflict) {
		t.Fatal("old migration source grant survived discard", err)
	}
	if staged, err := l.host.store.ArchiveRoot(context.Background(), grant.ID); err != nil || !staged {
		t.Fatal("discard erased permanent stage provenance", staged, err)
	}
	if _, err := l.host.store.AuthorizeRoot(context.Background(), grant.Source); err == nil {
		t.Fatal("discarded root reactivated")
	}
}

func TestArchivesExactMultipartAndVisibleFailures(t *testing.T) {
	valid := archiveZIP(t, "safe", "ok", zip.Store)
	for _, tc := range []struct {
		name   string
		fields []archiveUploadField
	}{
		{"duplicate", []archiveUploadField{{"part-1", "a.zip", valid}, {"part-1", "b.zip", valid}}},
		{"extra", []archiveUploadField{{"part-2", "a.zip", valid}}},
		{"noncanonical", []archiveUploadField{{"part-01", "a.zip", valid}}},
		{"unknown", []archiveUploadField{{"rootPath", "a.zip", valid}}},
		{"unsupported extension", []archiveUploadField{{"part-1", "a.tar", valid}}},
		{"empty bytes", []archiveUploadField{{"part-1", "a.zip", nil}}},
		{"empty set", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, session := archiveTestHost(t)
			a := archiveStart(t, l, session, 1)
			a = archiveUpload(t, l, session, a.ID, tc.fields, 409)
			if a.State != "failed" || a.Error == "" || a.RootID != "" || a.ManifestSHA256 != "" {
				t.Fatal(a)
			}
			again := archiveDecode(t, archiveCommand(t, l, session, "GET", "/api/v1/archives/"+a.ID, "", 200))
			if again.State != "failed" || again.Error != a.Error {
				t.Fatal("failed state not durable", again)
			}
		})
	}
}

func TestArchivesExtractionFailuresAndOutsideSentinel(t *testing.T) {
	for _, kind := range []string{"traversal", "crc", "ratio", "unsupported"} {
		t.Run(kind, func(t *testing.T) {
			l, session := archiveTestHost(t)
			sentinel := filepath.Join(l.host.root, "sentinel")
			if err := os.WriteFile(sentinel, []byte("unchanged"), 0600); err != nil {
				t.Fatal(err)
			}
			data := archiveZIP(t, "safe", "payload", zip.Store)
			wantError := "extraction_failed"
			switch kind {
			case "traversal":
				data = archiveZIP(t, "../../../sentinel", "changed", zip.Store)
				wantError = "unsafe_archive"
			case "crc":
				reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
				if err != nil {
					t.Fatal(err)
				}
				offset, err := reader.File[0].DataOffset()
				if err != nil {
					t.Fatal(err)
				}
				data[offset] ^= 0xff
			case "ratio":
				data = archiveZIP(t, "bomb", strings.Repeat("x", 100000), zip.Deflate)
				wantError = "extraction_limit"
			case "unsupported":
				data = []byte(strings.Repeat("not a ZIP", 100))
				wantError = "unsupported_archive"
			}
			a := archiveStart(t, l, session, 1)
			a = archiveUpload(t, l, session, a.ID, []archiveUploadField{{"part-1", "archive.zip", data}}, 200)
			a = archiveDecode(t, archiveCommand(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/extract", `{"confirmed":true}`, 409))
			if a.State != "failed" || a.Error != wantError || a.RootID != "" || a.ManifestSHA256 != "" || len(a.Entries) != 0 {
				t.Fatal(a)
			}
			stored, err := l.host.store.Archive(archiveOwnerContext(session), a.ID)
			if err != nil || stored.Evidence != nil || stored.RootID != "" {
				t.Fatal("failed extraction published evidence", stored, err)
			}
			got, err := os.ReadFile(sentinel)
			if err != nil || string(got) != "unchanged" {
				t.Fatal("outside sentinel changed", string(got), err)
			}
			archiveCommand(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/discard", `{"confirmed":true}`, 200)
		})
	}
}

func TestArchivesOwnerIsolationRevisionAndRootInjection(t *testing.T) {
	l, session := archiveTestHost(t)
	a := archiveStart(t, l, session, 1)
	editor, err := l.host.store.SavePrincipal(archiveOwnerContext(session), catalog.Principal{Username: "editor", Role: "editor", Hash: strings.Repeat("x", 100)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	other := session
	other.principal = editor
	for _, url := range []string{"/api/v1/archives", "/api/v1/archives/" + a.ID} {
		w := archiveCommand(t, l, other, "GET", url, "", 403)
		if strings.Contains(w.Body.String(), a.ID) {
			t.Fatal("archive existence leaked")
		}
	}
	for _, body := range []string{
		fmt.Sprintf(`{"id":%q,"expectedParts":1,"confirmed":true,"path":"/outside"}`, uuid.NewString()),
		`{"id":"../../outside","expectedParts":1,"confirmed":true}`,
		fmt.Sprintf(`{"id":%q,"expectedParts":1,"confirmed":false}`, uuid.NewString()),
	} {
		archiveCommand(t, l, session, "POST", "/api/v1/archives/start", body, 400)
	}
	archiveCommand(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/extract", `{"confirmed":false}`, 400)
	archiveCommand(t, l, session, "DELETE", "/api/v1/archives/"+a.ID, `{"confirmed":false}`, 400)
	if err := l.host.store.SetOwnerHash(context.Background(), 1, strings.Repeat("p", 100)); err != nil {
		t.Fatal(err)
	}
	archiveCommand(t, l, session, "GET", "/api/v1/archives/"+a.ID, "", 403)
	session.principal, err = l.host.store.Principal(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	archiveCommand(t, l, session, "GET", "/api/v1/archives/"+a.ID, "", 200)
}

func TestArchivesInterruptedAndUnjournaledInodesNeverAdopted(t *testing.T) {
	t.Run("interrupted upload", func(t *testing.T) {
		l, session := archiveTestHost(t)
		a := archiveStart(t, l, session, 1)
		if err := l.host.store.BeginArchiveUpload(archiveOwnerContext(session), a.ID); err != nil {
			t.Fatal(err)
		}
		a = archiveDecode(t, archiveCommand(t, l, session, "GET", "/api/v1/archives/"+a.ID, "", 200))
		if a.State != "failed" || a.Error != "interrupted" {
			t.Fatal(a)
		}
	})
	t.Run("interrupted extraction", func(t *testing.T) {
		l, session := archiveTestHost(t)
		a := archiveStart(t, l, session, 1)
		data := archiveZIP(t, "safe", "x", zip.Store)
		a = archiveUpload(t, l, session, a.ID, []archiveUploadField{{"part-1", "a.zip", data}}, 200)
		if err := l.host.store.BeginArchiveExtraction(archiveOwnerContext(session), a.ID); err != nil {
			t.Fatal(err)
		}
		if err := l.host.store.Close(); err != nil {
			t.Fatal(err)
		}
		var err error
		l.host.store, err = catalog.Open(context.Background(), l.host.root)
		if err != nil {
			t.Fatal(err)
		}
		a = archiveDecode(t, archiveCommand(t, l, session, "GET", "/api/v1/archives/"+a.ID, "", 200))
		if a.State != "failed" || a.Error != "interrupted" || a.RootID != "" || a.ManifestSHA256 != "" {
			t.Fatal(a)
		}
	})
	t.Run("unjournaled stage", func(t *testing.T) {
		l, session := archiveTestHost(t)
		id := uuid.NewString()
		if err := l.host.store.CreateArchive(archiveOwnerContext(session), id, 1); err != nil {
			t.Fatal(err)
		}
		base, err := source.ArchiveStagingRoot(l.host.root, true)
		if err != nil {
			t.Fatal(err)
		}
		root, _, err := base.CreateArchiveStage(id)
		if err != nil {
			t.Fatal(err)
		}
		a := archiveDecode(t, archiveCommand(t, l, session, "GET", "/api/v1/archives/"+id, "", 200))
		if a.State != "failed" || a.Error != "interrupted" {
			t.Fatal(a)
		}
		a = archiveDecode(t, archiveCommand(t, l, session, "DELETE", "/api/v1/archives/"+id, `{"confirmed":true}`, 409))
		if a.State != "discarding" || a.Error != "discard_failed" {
			t.Fatal(a)
		}
		if err := root.Available(); err != nil {
			t.Fatal("unjournaled directory was adopted for cleanup", err)
		}
	})
	t.Run("part inode replaced", func(t *testing.T) {
		l, session := archiveTestHost(t)
		a := archiveStart(t, l, session, 1)
		data := archiveZIP(t, "safe", "x", zip.Store)
		a = archiveUpload(t, l, session, a.ID, []archiveUploadField{{"part-1", "a.zip", data}}, 200)
		stored, err := l.host.store.Archive(archiveOwnerContext(session), a.ID)
		if err != nil {
			t.Fatal(err)
		}
		filename := filepath.Join(stored.Stage.Root.Path, "parts", archivePartName(1))
		if err := os.Rename(filename, filename+".held"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, data, 0600); err != nil {
			t.Fatal(err)
		}
		a = archiveDecode(t, archiveCommand(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/extract", `{"confirmed":true}`, 409))
		if a.State != "failed" || a.Error != "staging_identity_changed" || a.RootID != "" {
			t.Fatal(a)
		}
	})
	t.Run("stage inode replaced", func(t *testing.T) {
		l, session := archiveTestHost(t)
		a := archiveStart(t, l, session, 1)
		stored, err := l.host.store.Archive(archiveOwnerContext(session), a.ID)
		if err != nil {
			t.Fatal(err)
		}
		name := stored.Stage.Root.Path
		if err := os.Rename(name, name+".held"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(name, "sentinel")
		if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
		a = archiveUpload(t, l, session, a.ID, []archiveUploadField{{"part-1", "a.zip", archiveZIP(t, "safe", "x", zip.Store)}}, 409)
		if a.State != "failed" || a.Error != "staging_identity_changed" {
			t.Fatal(a)
		}
		archiveCommand(t, l, session, "DELETE", "/api/v1/archives/"+a.ID, `{"confirmed":true}`, 409)
		if got, err := os.ReadFile(marker); err != nil || string(got) != "keep" {
			t.Fatal("replacement inode adopted for cleanup", string(got), err)
		}
	})
}

func TestArchivesQuotasWorkSerializationAndDiscardBusyFence(t *testing.T) {
	l, session := archiveTestHost(t)
	a, b := archiveStart(t, l, session, 1), archiveStart(t, l, session, 1)
	newID := uuid.NewString()
	start := fmt.Sprintf(`{"id":%q,"expectedParts":1,"confirmed":true}`, newID)
	archiveCommand(t, l, session, "POST", "/api/v1/archives/start", start, 429)
	l.host.importMu.Lock()
	archiveCommand(t, l, session, "GET", "/api/v1/archives", "", 429)
	l.host.importMu.Unlock()
	archiveCommand(t, l, session, "DELETE", "/api/v1/archives/"+b.ID, `{"confirmed":true}`, 200)
	archiveCommand(t, l, session, "POST", "/api/v1/archives/start", start, 200)
	data := archiveZIP(t, "safe", "x", zip.Store)
	a = archiveUpload(t, l, session, a.ID, []archiveUploadField{{"part-1", "a.zip", data}}, 200)
	a = archiveDecode(t, archiveCommand(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/extract", `{"confirmed":true}`, 200))
	ctx := archiveOwnerContext(session)
	grant, err := l.host.store.ArchiveReadyRoot(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	editor, err := l.host.store.SavePrincipal(ctx, catalog.Principal{Username: "other", Role: "editor", Hash: strings.Repeat("x", 100)}, 0)
	if err != nil {
		t.Fatal(err)
	}
	editorCtx := catalog.WithAuthority(context.Background(), catalog.Authority{Principal: editor, Capability: catalog.ReadLibrary})
	if _, err := l.host.store.AuthorizedRoot(editorCtx, grant.ID); !errors.Is(err, catalog.ErrForbidden) {
		t.Fatal("generic editor lookup exposed private stage", err)
	}
	db, err := storage.Open(filepath.Join(l.host.root, "catalog.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	operation := uuid.NewString()
	plan := fmt.Sprintf(`{"Files":[{"SourceRoot":%q}]}`, string(grant.ID))
	if _, err := db.Exec("INSERT INTO operations(id,request_hash,mode,state,plan) VALUES(?,'test','copy','running',?)", operation, plan); err != nil {
		t.Fatal(err)
	}
	archiveCommand(t, l, session, "DELETE", "/api/v1/archives/"+a.ID, `{"confirmed":true}`, 429)
	current, err := l.host.store.AuthorizedRoot(ctx, grant.ID)
	if err != nil || !current.Active || current.Revision != grant.Revision {
		t.Fatal("busy discard changed active migration fence", current, err)
	}
	if _, err := db.Exec("DELETE FROM operations WHERE id=?", operation); err != nil {
		t.Fatal(err)
	}
	archiveCommand(t, l, session, "DELETE", "/api/v1/archives/"+a.ID, `{"confirmed":true}`, 200)
}

func TestArchivesTruncatedMultipartNeverUploaded(t *testing.T) {
	l, session := archiveTestHost(t)
	a := archiveStart(t, l, session, 1)
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	file, err := writer.CreateFormFile("part-1", "a.zip")
	if err != nil {
		t.Fatal(err)
	}
	file.Write(archiveZIP(t, "safe", "x", zip.Store))
	// No final multipart boundary: writing archive bytes alone is not completion.
	w := archiveCall(t, l, session, "POST", "/api/v1/archives/"+a.ID+"/parts", writer.FormDataContentType(), &b, 409)
	a = archiveDecode(t, w)
	if a.State != "failed" || a.RootID != "" || a.ManifestSHA256 != "" {
		t.Fatal(a)
	}
}

type archiveCancelReader struct {
	reader io.Reader
	cancel context.CancelFunc
}

func (r archiveCancelReader) Read(p []byte) (int, error) {
	r.cancel()
	return r.reader.Read(p)
}

func TestArchivesSessionRevocationAndInterruptedRequest(t *testing.T) {
	l, session := archiveTestHost(t)
	a := archiveStart(t, l, session, 1)
	expired := session
	expired.expires = time.Now().Add(-time.Second)
	archiveCommand(t, l, expired, "GET", "/api/v1/archives", "", 403)
	revoked := session
	revoked.revoked = make(chan struct{})
	close(revoked.revoked)
	archiveCommand(t, l, revoked, "GET", "/api/v1/archives", "", 403)
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	file, err := writer.CreateFormFile("part-1", "a.zip")
	if err != nil {
		t.Fatal(err)
	}
	file.Write(archiveZIP(t, "safe", "x", zip.Store))
	writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest("POST", "/api/v1/archives/"+a.ID+"/parts", archiveCancelReader{&b, cancel}).WithContext(ctx)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	l.archivesRequest(response, request, session)
	if response.Code != 409 {
		t.Fatal("canceled upload did not persist failure", response.Code, response.Body.String())
	}
	a = archiveDecode(t, response)
	if a.State != "failed" || a.RootID != "" || a.ManifestSHA256 != "" {
		t.Fatal(a)
	}
}
