package drivesync

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/tiff"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/driveprovider"
	"github.com/otuschhoff/piclib/internal/source"
)

func generatedRaster(t *testing.T, format string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 20, 10))
	for y := range 10 {
		for x := range 20 {
			img.Set(x, y, color.RGBA{R: uint8(x * 11), G: uint8(y * 23), B: 53, A: 255})
		}
	}
	var b bytes.Buffer
	var err error
	switch format {
	case "png":
		err = png.Encode(&b, img)
	case "tiff":
		err = tiff.Encode(&b, img, &tiff.Options{Compression: tiff.Uncompressed})
	default:
		t.Fatal("unsupported generated test format")
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPNGAndTIFFNativeOperationsPreserveBytesAndConverge(t *testing.T) {
	for _, extension := range []string{"png", "tif", "tiff"} {
		t.Run(extension, func(t *testing.T) {
			format := extension
			if format == "tif" {
				format = "tiff"
			}
			data := generatedRaster(t, format)
			f := fixture(t, false)
			f.service.cfg.Inspect = func(ctx context.Context, root source.Root, name string, sig source.Signature) (out catalog.Extraction, err error) {
				err = (&source.Verifier{}).WithFile(ctx, root, name, sig, func(file *os.File) error {
					dimensions, actual, err := image.DecodeConfig(file)
					out = catalog.Extraction{Format: strings.ToUpper(actual), Width: dimensions.Width, Height: dimensions.Height, Metadata: json.RawMessage(`{"tags":{}}`)}
					return err
				})
				return out, err
			}
			f.provider.files["generated"] = driveprovider.File{ID: "generated", Name: "generated." + extension, MIMEType: "image/" + format, OwnedByMe: true, Parents: []string{"folder"}, Size: int64(len(data)), ETag: `"generated"`}
			f.provider.data["generated"] = data
			p, err := f.service.Preview(f.ctx, f.selection.ID)
			if err != nil {
				t.Fatal(err)
			}
			p = f.approve(t, p, "keep-remote")
			if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
				t.Fatal(err)
			}
			finishNativeImports(t, f, p.ID)
			if err := f.service.Run(f.ctx, p.ID, nil); err != nil {
				t.Fatal(err)
			}
			files, err := f.store.DriveFiles(f.ctx, f.root.ID, "Photos")
			if err != nil || len(files) != 1 || files[0].Format != format {
				t.Fatalf("native format publication: %v %v", files, err)
			}
			got, err := os.ReadFile(filepath.Join(f.root.Source.Path, files[0].Path))
			if err != nil || hash(got) != hash(data) {
				t.Fatal("native raster import changed original bytes")
			}
			next, err := f.service.Preview(f.ctx, f.selection.ID)
			if err != nil || len(next.Items) != 1 || next.Items[0].Classification != "in_sync" {
				t.Fatalf("raster format silently skipped or did not converge: %v %v", next.Items, err)
			}
		})
	}
}

func TestCanonicalFormatsAndMIMERejectUnknownContent(t *testing.T) {
	for input, expected := range map[string]string{"JPEG": "jpeg", "JPG": "jpeg", "PNG": "png", "TIFF": "tiff", "TIF": "tiff", "ORF": "orf"} {
		got, err := canonicalPayloadFormat(input)
		if err != nil || got != expected {
			t.Fatalf("canonical %s: %s %v", input, got, err)
		}
	}
	for _, unsupported := range []string{"", "gif", "webp", "heic", "mp4"} {
		if _, err := canonicalPayloadFormat(unsupported); err == nil {
			t.Fatal("unsupported format silently defaulted")
		}
	}
	for _, mime := range []string{"image/png", "image/tiff", "image/jpeg", "image/x-olympus-orf", "application/octet-stream", "application/rdf+xml"} {
		if !payloadMIME(mime) {
			t.Fatalf("supported MIME rejected: %s", mime)
		}
	}
	for _, mime := range []string{"video/mp4", "application/vnd.google-apps.document", "application/vnd.google-apps.shortcut", "text/html"} {
		if payloadMIME(mime) {
			t.Fatalf("unsupported MIME accepted: %s", mime)
		}
	}
}
