package runtimehost

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/scanning"
)

func TestDerivativeDoesNotOutliveBrowserAuthorization(t *testing.T) {
	for _, kind := range []string{"preview", "thumbnail"} {
		t.Run(kind, func(t *testing.T) {
			h, _, client, _, path, file := productionMediaHost(t)
			entered, release := make(chan struct{}), make(chan struct{})
			render := func(ctx context.Context, _ *os.File) ([]byte, string, error) {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, "", ctx.Err()
				}
				data, err := os.ReadFile(path)
				return data, "{}", err
			}
			h.scanner.Render = render
			h.scanner.RenderPreview = render
			type outcome struct {
				response *http.Response
				err      error
			}
			result := make(chan outcome, 1)
			go func() {
				response, err := client.client.Get(client.base + "/api/v1/media/files/" + file.ID + "/" + kind + "?revision=" + file.SourceRevision)
				result <- outcome{response, err}
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("renderer not entered")
			}
			client.call("POST", "/api/v1/session/logout", "{}", 200).Body.Close()
			close(release)
			select {
			case got := <-result:
				if got.err != nil {
					t.Fatal(got.err)
				}
				defer got.response.Body.Close()
				if got.response.StatusCode != 401 {
					t.Fatalf("revoked session received derivative: %d", got.response.StatusCode)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("render did not settle")
			}
		})
	}
}

func TestOriginalReaderChecksEachBoundedReadAndCancellation(t *testing.T) {
	denied := errors.New("source grant revoked")
	checks := 0
	reader := guardedOriginal{ReadSeeker: bytes.NewReader(make([]byte, 512<<10)), ctx: context.Background(), check: func() error {
		checks++
		if checks > 1 {
			return denied
		}
		return nil
	}}
	buffer := make([]byte, 512<<10)
	n, err := reader.Read(buffer)
	if err != nil || n != 128<<10 {
		t.Fatalf("unbounded read: %d %v", n, err)
	}
	n, err = reader.Read(buffer)
	if n != 0 || !errors.Is(err, denied) || !errors.Is(reader.failure, denied) {
		t.Fatalf("revoked source read: %d %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reader.ctx = ctx
	if _, err := io.ReadAll(&reader); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestNativeChooserRejectsQueriesAndReadsNoDropPaths(t *testing.T) {
	h, store, client := productionHost(t)
	h.SetScanner(scanning.New(store, nil))
	client.call("POST", "/api/v1/desktop/import-intent/choose?unexpected=1", "{}", 400).Body.Close()
	client.call("POST", "/api/v1/desktop/library-check-failure", `{"error":"not a test harness"}`, 404).Body.Close()
	if err := h.RecordImportIntent([]string{"/definitely/not/read/photo.jpg"}, "native desktop drop"); err != nil {
		t.Fatal(err)
	}
	intent := decodeResponse[ImportIntent](t, client.call("GET", "/api/v1/desktop/import-intent", "", 200))
	if len(intent.Names) != 1 || intent.Names[0] != "photo.jpg" || intent.Source != "native desktop drop" {
		t.Fatalf("native drop intent: %+v", intent)
	}
}
