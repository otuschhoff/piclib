package imaging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"piclib/internal/metadata"
	"piclib/internal/worker"
)

const MaxPixels = 64_000_000

type NativeInfo struct {
	Protocol     int    `json:"protocol"`
	LibRaw       string `json:"libraw"`
	ErrorMessage string `json:"error"`
	Code         string `json:"code"`
	Make         string `json:"make"`
	Model        string `json:"model"`
	RawWidth     int    `json:"rawWidth"`
	RawHeight    int    `json:"rawHeight"`
	ActiveLeft   int    `json:"activeLeft"`
	ActiveTop    int    `json:"activeTop"`
	ActiveWidth  int    `json:"activeWidth"`
	ActiveHeight int    `json:"activeHeight"`
	Bits         int    `json:"bits"`
	Flip         int    `json:"flip"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	Warnings     int    `json:"warnings"`
	Kind         string `json:"kind"`
	Length       int    `json:"length"`
}

type DecodeError struct{ Code, Message string }

func (e *DecodeError) Error() string { return e.Code + ": " + e.Message }

type Provenance struct {
	Format           string     `json:"format"`
	Method           string     `json:"method"`
	Recipe           string     `json:"recipe"`
	Orientation      int        `json:"orientation"`
	OrientationBasis string     `json:"orientationBasis"`
	InputWidth       int        `json:"inputWidth"`
	InputHeight      int        `json:"inputHeight"`
	Width            int        `json:"width"`
	Height           int        `json:"height"`
	CropMappingKnown bool       `json:"cropMappingKnown"`
	DifferentAspect  bool       `json:"differentAspect"`
	Fallback         string     `json:"fallback"`
	Raw              NativeInfo `json:"raw"`
}

type Preview struct {
	JPEG       []byte          `json:"-"`
	Provenance Provenance      `json:"provenance"`
	Metadata   metadata.Result `json:"metadata"`
}

type Tools struct {
	Directory  string
	Supervisor *worker.Supervisor
	Metadata   metadata.Reader
}

func New(directory string) (*Tools, error) {
	if !filepath.IsAbs(directory) {
		return nil, fmt.Errorf("native tool directory must be absolute")
	}
	for _, path := range []string{"piclib-raw-worker"} {
		info, err := os.Stat(filepath.Join(directory, path))
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("missing bundled native tool %s; run make setup-native: %v", path, err)
		}
		if path == "piclib-raw-worker" && info.Mode().Perm()&0o111 == 0 {
			return nil, fmt.Errorf("native worker is not executable")
		}
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	supervisor := worker.New()
	return &Tools{Directory: directory, Supervisor: supervisor,
		Metadata: metadata.Reader{Executable: executable, Supervisor: supervisor}}, nil
}

func (t *Tools) native(ctx context.Context, file *os.File, operation string) (NativeInfo, []byte, error) {
	// Opening /dev/fd/3 on macOS shares the inherited descriptor's file offset.
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return NativeInfo{}, nil, fmt.Errorf("rewind native input: %w", err)
	}
	data, err := t.Supervisor.Run(ctx, filepath.Join(t.Directory, "piclib-raw-worker"),
		[]string{"v1", operation, strconv.Itoa(MaxPixels), "256"}, file, MaxPixels*3+(16<<10))
	if err != nil {
		return NativeInfo{}, nil, err
	}
	line, payload, ok := bytes.Cut(data, []byte{'\n'})
	if !ok || len(line) > 16<<10 {
		return NativeInfo{}, nil, fmt.Errorf("invalid worker protocol header")
	}
	var info NativeInfo
	if err := json.Unmarshal(line, &info); err != nil || info.Protocol != 1 {
		return NativeInfo{}, nil, fmt.Errorf("invalid worker protocol response: %v", err)
	}
	if info.ErrorMessage != "" {
		return info, nil, &DecodeError{Code: info.Code, Message: info.ErrorMessage}
	}
	if strings.TrimSuffix(info.LibRaw, "-Release") != "0.22.0" {
		return info, nil, fmt.Errorf("worker LibRaw version %q != pinned 0.22.0", info.LibRaw)
	}
	if info.Length != len(payload) || info.Length < 0 {
		return info, nil, fmt.Errorf("worker payload length mismatch")
	}
	return info, payload, nil
}

func (t *Tools) Identify(ctx context.Context, path string) (NativeInfo, error) {
	file, err := openSource(path)
	if err != nil {
		return NativeInfo{}, err
	}
	defer file.Close()
	info, _, err := t.native(ctx, file, "identify")
	return info, err
}

func openSource(path string) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 512<<20 {
		closeErr := file.Close()
		return nil, errors.Join(fmt.Errorf("source must be a non-empty regular file <=512 MiB: %v", err), closeErr)
	}
	return file, nil
}

// Render never writes the source. forceDecode exercises sensor decoding independently of embedded JPEGs.
func (t *Tools) Render(ctx context.Context, path string, edge int, forceDecode bool) (Preview, error) {
	if edge < 32 || edge > 4096 {
		return Preview{}, fmt.Errorf("preview edge must be between 32 and 4096 pixels")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	file, err := openSource(path)
	if err != nil {
		return Preview{}, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return Preview{}, err
	}
	meta, err := t.Metadata.ReadFile(ctx, file)
	if err != nil {
		return Preview{}, err
	}
	provenance := Provenance{Orientation: meta.Orientation, OrientationBasis: "EXIF IFD0"}
	var magic [2]byte
	if _, err := file.ReadAt(magic[:], 0); err != nil {
		return Preview{}, err
	}
	var pixels image.Image
	if magic == [2]byte{0xff, 0xd8} {
		if forceDecode {
			return Preview{}, fmt.Errorf("forced LibRaw sensor decode requires a RAW source, not JPEG")
		}
		provenance.Format, provenance.Method, provenance.Recipe = "JPEG", "jpeg", "jpeg-orient-srgb-assumed-v1"
		config, err := jpeg.DecodeConfig(io.NewSectionReader(file, 0, before.Size()))
		if err != nil || !validDimensions(config.Width, config.Height) {
			return Preview{}, fmt.Errorf("invalid or over-budget JPEG dimensions: %v", err)
		}
		pixels, err = jpeg.Decode(io.NewSectionReader(file, 0, before.Size()))
		if err != nil {
			return Preview{}, fmt.Errorf("decode JPEG: %w", err)
		}
		provenance.CropMappingKnown = true
	} else {
		provenance.Format = "RAW"
		operation := "thumb"
		if forceDecode {
			operation = "decode"
		}
		raw, payload, err := t.native(ctx, file, operation)
		var nativeError *DecodeError
		if errors.As(err, &nativeError) && nativeError.Code == "no_thumbnail" && !forceDecode {
			provenance.Fallback = nativeError.Error()
			operation = "decode"
			raw, payload, err = t.native(ctx, file, operation)
		}
		if err != nil {
			return Preview{}, err
		}
		pixels, err = nativePixels(raw, payload)
		if err != nil {
			return Preview{}, err
		}
		if operation == "thumb" && max(pixels.Bounds().Dx(), pixels.Bounds().Dy()) < edge {
			provenance.Fallback = "embedded preview smaller than requested edge"
			operation = "decode"
			raw, payload, err = t.native(ctx, file, operation)
			if err != nil {
				return Preview{}, err
			}
			pixels, err = nativePixels(raw, payload)
			if err != nil {
				return Preview{}, err
			}
		}
		provenance.Raw, provenance.Method = raw, "embedded"
		provenance.Recipe = "libraw-embedded-main-exif-orientation-v1"
		if operation == "decode" {
			provenance.Method, provenance.CropMappingKnown = "decoded", true
			provenance.Recipe = "libraw-full-bilinear-camera-wb-srgb-no-auto-bright-v1"
		}
		if meta.Assumed {
			provenance.OrientationBasis = "LibRaw flip"
			orientation, ok := map[int]int{0: 1, 3: 3, 5: 8, 6: 6}[raw.Flip]
			if !ok {
				return Preview{}, fmt.Errorf("unsupported LibRaw orientation flip %d", raw.Flip)
			}
			provenance.Orientation = orientation
		}
		a, b := pixels.Bounds().Dx()*raw.ActiveHeight, pixels.Bounds().Dy()*raw.ActiveWidth
		provenance.DifferentAspect = a != b && abs(a-b)*100 > max(a, b)*2
	}
	if meta.Assumed && provenance.OrientationBasis == "EXIF IFD0" {
		provenance.OrientationBasis = "assumed identity (no EXIF orientation)"
	}
	provenance.InputWidth, provenance.InputHeight = pixels.Bounds().Dx(), pixels.Bounds().Dy()
	pixels, err = orient(ctx, pixels, provenance.Orientation)
	if err != nil {
		return Preview{}, err
	}
	width, height := pixels.Bounds().Dx(), pixels.Bounds().Dy()
	if max(width, height) > edge {
		if width >= height {
			height, width = max(1, height*edge/width), edge
		} else {
			width, height = max(1, width*edge/height), edge
		}
	}
	small := image.NewNRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(small, small.Bounds(), pixels, pixels.Bounds(), draw.Src, nil)
	var output bytes.Buffer
	if err := jpeg.Encode(&output, small, &jpeg.Options{Quality: 90}); err != nil {
		return Preview{}, err
	}
	if err := ctx.Err(); err != nil {
		return Preview{}, err
	}
	after, err := file.Stat()
	if err != nil || before.Size() != after.Size() || before.ModTime() != after.ModTime() {
		return Preview{}, fmt.Errorf("source changed while rendering: %v", err)
	}
	provenance.Width, provenance.Height = width, height
	return Preview{JPEG: output.Bytes(), Metadata: meta, Provenance: provenance}, nil
}

func validDimensions(width, height int) bool {
	return width > 0 && height > 0 && width <= 32768 && height <= 32768 && int64(width)*int64(height) <= MaxPixels
}

func nativePixels(info NativeInfo, payload []byte) (image.Image, error) {
	if info.Kind == "jpeg" {
		config, err := jpeg.DecodeConfig(bytes.NewReader(payload))
		if err != nil || !validDimensions(config.Width, config.Height) {
			return nil, fmt.Errorf("invalid embedded JPEG dimensions: %v", err)
		}
		return jpeg.Decode(bytes.NewReader(payload))
	}
	if info.Kind != "rgb8" || !validDimensions(info.Width, info.Height) || len(payload) != info.Width*info.Height*3 {
		return nil, fmt.Errorf("invalid worker RGB layout")
	}
	result := image.NewNRGBA(image.Rect(0, 0, info.Width, info.Height))
	for i, j := 0, 0; i < len(payload); i, j = i+3, j+4 {
		copy(result.Pix[j:j+3], payload[i:i+3])
		result.Pix[j+3] = 255
	}
	return result, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func orient(ctx context.Context, source image.Image, orientation int) (image.Image, error) {
	if orientation < 1 || orientation > 8 {
		return nil, fmt.Errorf("invalid orientation %d", orientation)
	}
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	dw, dh := width, height
	if orientation >= 5 {
		dw, dh = height, width
	}
	result := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < height; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < width; x++ {
			dx, dy := x, y
			switch orientation {
			case 2:
				dx = width - 1 - x
			case 3:
				dx, dy = width-1-x, height-1-y
			case 4:
				dy = height - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = height-1-y, x
			case 7:
				dx, dy = height-1-y, width-1-x
			case 8:
				dx, dy = y, width-1-x
			}
			result.Set(dx, dy, source.At(x+source.Bounds().Min.X, y+source.Bounds().Min.Y))
		}
	}
	return result, nil
}
