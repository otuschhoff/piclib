package testutil

import (
	"bytes"
	"embed"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

//go:embed native/manifest.json
var nativeManifest embed.FS

func NativeFixture(t testing.TB, name string) string {
	t.Helper()
	data, err := nativeManifest.ReadFile("native/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]struct{ SHA256, License, Origin string }
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	entry, ok := manifest[name]
	if !ok || filepath.Base(name) != name || entry.License != "CC0-1.0" || entry.Origin == "" {
		t.Fatalf("unlicensed or unknown native fixture %q", name)
	}
	root := os.Getenv("PICLIB_NATIVE_FIXTURES")
	if !filepath.IsAbs(root) {
		t.Fatal("PICLIB_NATIVE_FIXTURES must name the restored fixture directory; run make setup-fixtures")
	}
	source := filepath.Join(root, name)
	if err := VerifySHA256(source, entry.SHA256); err != nil {
		t.Fatalf("native fixture unavailable or corrupt; run make setup-fixtures: %v", err)
	}
	data, err = os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, path := range []string{source, path} {
			if err := VerifySHA256(path, entry.SHA256); err != nil {
				t.Error(err)
			}
		}
	})
	return path
}

func SyntheticJPEG(t testing.TB, orientation uint16) string {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, 96, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 96; x++ {
			value := color.NRGBA{R: 220, A: 255}
			if x >= 48 {
				value = color.NRGBA{G: 220, A: 255}
			}
			if y >= 32 {
				value.B = 220
			}
			pixels.SetNRGBA(x, y, value)
		}
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, pixels, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	// A synthetic EXIF IFD with only Orientation; no private camera/photo metadata.
	exif := make([]byte, 32)
	copy(exif, "Exif\x00\x00II")
	binary.LittleEndian.PutUint16(exif[8:], 42)
	binary.LittleEndian.PutUint32(exif[10:], 8)
	binary.LittleEndian.PutUint16(exif[14:], 1)
	binary.LittleEndian.PutUint16(exif[16:], 0x112)
	binary.LittleEndian.PutUint16(exif[18:], 3)
	binary.LittleEndian.PutUint32(exif[20:], 1)
	binary.LittleEndian.PutUint16(exif[24:], orientation)
	result := []byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}
	result = append(result, exif...)
	result = append(result, encoded.Bytes()[2:]...)
	path := filepath.Join(t.TempDir(), "synthetic.jpg")
	if err := os.WriteFile(path, result, 0o444); err != nil {
		t.Fatal(err)
	}
	return path
}
