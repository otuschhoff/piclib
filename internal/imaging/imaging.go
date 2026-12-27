package imaging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"strings"
	"time"

	libraw "github.com/otuschhoff/libraw-go"
	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"
	"golang.org/x/sync/semaphore"

	"github.com/otuschhoff/piclib/internal/metadata"
	"github.com/otuschhoff/piclib/internal/source"
)

const MaxPixels = 64_000_000
const RenderMemoryBytes = 1 << 30

type RawInfo struct {
	Decoder           string               `json:"decoder"`
	DecoderVersion    string               `json:"decoderVersion"`
	Layout            string               `json:"layout"`
	Capabilities      libraw.Capabilities  `json:"capabilities"`
	Diagnostics       []libraw.Diagnostic  `json:"diagnostics"`
	Calibration       libraw.Calibration   `json:"calibration"`
	CameraID          libraw.Value[string] `json:"cameraId"`
	CaptureMode       libraw.Value[string] `json:"captureMode"`
	Geometry          libraw.Geometry      `json:"geometry"`
	Make              string               `json:"make"`
	Model             string               `json:"model"`
	RawWidth          int                  `json:"rawWidth"`
	RawHeight         int                  `json:"rawHeight"`
	ActiveLeft        int                  `json:"activeLeft"`
	ActiveTop         int                  `json:"activeTop"`
	ActiveWidth       int                  `json:"activeWidth"`
	ActiveHeight      int                  `json:"activeHeight"`
	Bits              int                  `json:"bits"`
	Orientation       int                  `json:"orientation"`
	OrientationSource string               `json:"orientationSource"`
	SensorOrientation int                  `json:"sensorOrientation"`
	Width             int                  `json:"width"`
	Height            int                  `json:"height"`
	Kind              string               `json:"kind"`
}

type DecodeError struct{ Code, Message string }

func (e *DecodeError) Error() string                   { return e.Code + ": " + e.Message }
func (e *DecodeError) DecodeFailure() (string, string) { return e.Code, e.Message }

type Provenance struct {
	CatalogOrientation int     `json:"catalogOrientation,omitempty"`
	Format             string  `json:"format"`
	Method             string  `json:"method"`
	Recipe             string  `json:"recipe"`
	Orientation        int     `json:"orientation"`
	OrientationBasis   string  `json:"orientationBasis"`
	OrientationKnown   bool    `json:"orientationKnown"`
	InputWidth         int     `json:"inputWidth"`
	InputHeight        int     `json:"inputHeight"`
	Width              int     `json:"width"`
	Height             int     `json:"height"`
	CropMappingKnown   bool    `json:"cropMappingKnown"`
	DifferentAspect    bool    `json:"differentAspect"`
	Fallback           string  `json:"fallback"`
	Raw                RawInfo `json:"raw"`
}

type Preview struct {
	JPEG       []byte          `json:"-"`
	Provenance Provenance      `json:"provenance"`
	Metadata   metadata.Result `json:"metadata"`
}

// Info describes the encoded image dimensions, before EXIF orientation.
// When MetadataError is nonempty, Metadata is unset, not an absent-EXIF result.
type Info struct {
	Format        string
	Width, Height int
	Metadata      metadata.Result
	MetadataError string
	Raw           *RawInfo
}

type Tools struct {
	Budget   *libraw.Budget
	Metadata metadata.Reader
	Timeout  time.Duration
	// ResourceReleased is configured before use and must not block.
	ResourceReleased func()
	slot             chan struct{}
	metadataSlots    chan struct{}
	rawSlot          chan struct{}
	pixels           *semaphore.Weighted
}

func (t *Tools) resourceReleased(ctx context.Context) {
	if !backgroundRendering(ctx) && t.ResourceReleased != nil {
		t.ResourceReleased()
	}
}

func New() (*Tools, error) {
	budget, err := libraw.NewBudget(256 << 20)
	if err != nil {
		return nil, err
	}
	return &Tools{Budget: budget, Metadata: metadata.Reader{}, Timeout: 45 * time.Second, slot: make(chan struct{}, MaxRenderWorkers), metadataSlots: make(chan struct{}, source.MaxScanWorkers), rawSlot: make(chan struct{}, 1), pixels: semaphore.NewWeighted(RenderMemoryBytes)}, nil
}

func (t *Tools) acquirePixels(ctx context.Context, width, height int) (func(), error) {
	if t == nil || t.pixels == nil || !validDimensions(width, height) {
		return nil, fmt.Errorf("invalid or over-budget render dimensions")
	}
	// Reserve decoded pixels, orientation/scale intermediates and fixed scratch.
	bytes := int64(width)*int64(height)*16 + 32<<20
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backgroundRendering(ctx) {
		if !t.pixels.TryAcquire(bytes) {
			return nil, ErrBackgroundBusy
		}
	} else {
		if err := t.pixels.Acquire(ctx, bytes); err != nil {
			return nil, err
		}
	}
	return func() { t.pixels.Release(bytes); t.resourceReleased(ctx) }, nil
}

func (t *Tools) acquire(ctx context.Context) (context.Context, func(), error) {
	return t.acquireSlot(ctx, false)
}

func (t *Tools) acquireSlot(ctx context.Context, metadata bool) (context.Context, func(), error) {
	if t == nil || t.slot == nil || t.metadataSlots == nil || t.Budget == nil || t.Timeout <= 0 || t.Timeout > time.Minute {
		return nil, nil, fmt.Errorf("imaging tools require initialized budgets and a timeout of at most one minute")
	}
	slot := t.slot
	if metadata {
		slot = t.metadataSlots
	}
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	if err := ctx.Err(); err != nil {
		cancel()
		return nil, nil, err
	}
	if backgroundRendering(ctx) && !metadata {
		select {
		case slot <- struct{}{}:
		default:
			cancel()
			return nil, nil, ErrBackgroundBusy
		}
	} else {
		select {
		case slot <- struct{}{}:
		case <-ctx.Done():
			cancel()
			return nil, nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		<-slot
		cancel()
		t.resourceReleased(ctx)
		return nil, nil, err
	}
	return ctx, func() { <-slot; cancel(); t.resourceReleased(ctx) }, nil
}

func (t *Tools) Identify(ctx context.Context, path string) (RawInfo, error) {
	ctx, release, err := t.acquire(ctx)
	if err != nil {
		return RawInfo{}, err
	}
	defer release()
	file, err := openSource(path)
	if err != nil {
		return RawInfo{}, err
	}
	defer file.Close()
	result, err := t.rawOperation(ctx, file, "identify")
	if err != nil {
		return RawInfo{}, err
	}
	return result.Info, result.Close()
}

func openSource(path string) (*os.File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if _, err := sourceStat(file); err != nil {
		closeErr := file.Close()
		return nil, errors.Join(err, closeErr)
	}
	return file, nil
}

func sourceStat(file *os.File) (os.FileInfo, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 512<<20 {
		return nil, fmt.Errorf("source must be a non-empty regular file <=512 MiB")
	}
	return info, nil
}

func sourceUnchanged(file *os.File, before os.FileInfo) error {
	after, err := sourceStat(file)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return fmt.Errorf("source changed during image operation")
	}
	return nil
}

func sourceFormat(file *os.File) (string, error) {
	var magic [8]byte
	n, err := file.ReadAt(magic[:], 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	switch {
	case n >= 2 && magic[0] == 0xff && magic[1] == 0xd8:
		return "JPEG", nil
	case n == 8 && string(magic[:]) == "\x89PNG\r\n\x1a\n":
		return "PNG", nil
	case n >= 4:
		switch string(magic[:4]) {
		case "II*\x00", "MM\x00*":
			return "TIFF", nil
		case "IIRO", "IIRS", "MMOR", "MMSR":
			return "ORF", nil
		}
	}
	return "", fmt.Errorf("unsupported image magic")
}

func rasterConfig(format string, input io.Reader) (image.Config, error) {
	switch format {
	case "JPEG":
		return jpeg.DecodeConfig(input)
	case "PNG":
		return png.DecodeConfig(input)
	case "TIFF":
		return tiff.DecodeConfig(input)
	}
	return image.Config{}, fmt.Errorf("unsupported raster format %s", format)
}

type contextInput struct {
	ctx context.Context
	*io.SectionReader
}

func (r contextInput) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.SectionReader.Read(data)
}

func (r contextInput) ReadAt(data []byte, offset int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.SectionReader.ReadAt(data, offset)
}

// ReadFileInfo borrows the open source and preserves its current offset.
func (t *Tools) ReadFileInfo(ctx context.Context, file *os.File) (Info, error) {
	ctx, release, err := t.acquireSlot(ctx, true)
	if err != nil {
		return Info{}, err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	before, err := sourceStat(file)
	if err != nil {
		return Info{}, err
	}
	format, err := sourceFormat(file)
	if err != nil {
		return Info{}, err
	}
	var width, height int
	var rawInfo *RawInfo
	if format == "ORF" {
		result, err := t.rawOperation(ctx, file, "identify")
		if err != nil {
			return Info{}, err
		}
		raw := result.Info
		if err := result.Close(); err != nil {
			return Info{}, err
		}
		width, height = raw.ActiveWidth, raw.ActiveHeight
		if width == 0 || height == 0 {
			width, height = raw.RawWidth, raw.RawHeight
		}
		rawInfo = &raw
	} else {
		config, err := rasterConfig(format, contextInput{ctx, io.NewSectionReader(file, 0, before.Size())})
		if err != nil {
			return Info{}, fmt.Errorf("invalid %s image: %w", format, err)
		}
		width, height = config.Width, config.Height
	}
	if !validDimensions(width, height) {
		return Info{}, fmt.Errorf("invalid or over-budget %s dimensions", format)
	}
	meta, metadataErr := t.Metadata.ReadFile(ctx, file)
	if metadataErr == nil && rawInfo != nil {
		for _, diagnostic := range rawInfo.Diagnostics {
			meta.Warnings = append(meta.Warnings, "libraw-go "+diagnostic.Code+": "+diagnostic.Message)
		}
		for _, capability := range []struct {
			name  string
			value libraw.Capability
		}{{"embedded preview", rawInfo.Capabilities.Preview}, {"sensor decode", rawInfo.Capabilities.Raw}, {"default render", rawInfo.Capabilities.Render}} {
			if !capability.value.Available {
				meta.Warnings = append(meta.Warnings, "libraw-go "+capability.name+" unavailable: "+capability.value.Reason)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return Info{}, err
	}
	if err := sourceUnchanged(file, before); err != nil {
		return Info{}, err
	}
	info := Info{Format: format, Width: width, Height: height, Metadata: meta, Raw: rawInfo}
	if metadataErr != nil {
		info.Metadata = metadata.Result{}
		info.MetadataError = metadataErr.Error()
	}
	return info, nil
}

// Render never writes the source. forceDecode exercises sensor decoding independently of embedded JPEGs.
func (t *Tools) Render(ctx context.Context, path string, edge int, forceDecode bool) (Preview, error) {
	if err := ctx.Err(); err != nil {
		return Preview{}, err
	}
	if edge < 32 || edge > 4096 {
		return Preview{}, fmt.Errorf("preview edge must be between 32 and 4096 pixels")
	}
	file, err := openSource(path)
	if err != nil {
		return Preview{}, err
	}
	defer file.Close()
	return t.RenderFile(ctx, file, edge, forceDecode)
}

// RenderFile borrows the open source and uses offset-independent reads.
func (t *Tools) RenderFile(ctx context.Context, file *os.File, edge int, forceDecode bool) (result Preview, resultErr error) {
	if edge < 32 || edge > 4096 {
		return Preview{}, fmt.Errorf("preview edge must be between 32 and 4096 pixels")
	}
	override, _ := ctx.Value(orientationKey{}).(int)
	if override < 0 || override > 8 {
		return Preview{}, fmt.Errorf("invalid catalog orientation")
	}
	ctx, release, err := t.acquire(ctx)
	if err != nil {
		return Preview{}, err
	}
	defer release()
	if err := ctx.Err(); err != nil {
		return Preview{}, err
	}
	before, err := sourceStat(file)
	if err != nil {
		return Preview{}, err
	}
	format, err := sourceFormat(file)
	if err != nil {
		return Preview{}, err
	}
	meta, err := t.Metadata.ReadFile(ctx, file)
	provenance := Provenance{Orientation: meta.Orientation, OrientationBasis: "EXIF IFD0", OrientationKnown: !meta.Assumed}
	if err != nil {
		// Some real-world cameras/Android screenshot tools write a malformed
		// EXIF Orientation tag (e.g. LONG type 4 with value 0) on otherwise
		// valid JPEGs; render unrotated with explicit provenance instead of
		// failing thumbnail/preview generation with HTTP 500.
		if strings.Contains(err.Error(), "invalid EXIF orientation") {
			provenance = Provenance{Orientation: 1, OrientationBasis: "assumed (invalid EXIF orientation)", OrientationKnown: false}
		} else {
			return Preview{}, err
		}
	}
	var pixels image.Image
	if format != "ORF" {
		if forceDecode {
			return Preview{}, fmt.Errorf("forced ORF sensor decode requires an ORF source, not %s", format)
		}
		method := strings.ToLower(format)
		provenance.Format, provenance.Method, provenance.Recipe = format, method, method+"-orient-srgb-assumed-v1"
		config, err := rasterConfig(format, contextInput{ctx, io.NewSectionReader(file, 0, before.Size())})
		if err != nil || !validDimensions(config.Width, config.Height) {
			return Preview{}, fmt.Errorf("invalid or over-budget %s dimensions: %v", format, err)
		}
		releasePixels, err := t.acquirePixels(ctx, config.Width, config.Height)
		if err != nil {
			return Preview{}, err
		}
		defer releasePixels()
		input := contextInput{ctx, io.NewSectionReader(file, 0, before.Size())}
		switch format {
		case "JPEG":
			pixels, err = jpeg.Decode(input)
		case "PNG":
			pixels, err = png.Decode(input)
		case "TIFF":
			pixels, err = tiff.Decode(input)
		}
		if err != nil {
			return Preview{}, fmt.Errorf("decode %s: %w", format, err)
		}
		if pixels.Bounds().Dx() != config.Width || pixels.Bounds().Dy() != config.Height {
			return Preview{}, fmt.Errorf("%s dimensions changed during decoding", format)
		}
		provenance.CropMappingKnown = true
	} else {
		provenance.Format = "RAW"
		operation := "thumb"
		if forceDecode || override != 0 {
			operation = "decode"
		}
		rawOutput, err := t.rawOperation(ctx, file, operation)
		var nativeError *DecodeError
		if errors.As(err, &nativeError) && nativeError.Code == "no_thumbnail" && !forceDecode {
			provenance.Fallback = nativeError.Error()
			operation = "decode"
			rawOutput, err = t.rawOperation(ctx, file, operation)
		}
		if err != nil {
			return Preview{}, err
		}
		defer func() {
			resultErr = errors.Join(resultErr, rawOutput.Close())
			if resultErr != nil {
				result = Preview{}
			}
		}()
		pixels = rawOutput.Pixels
		fallback := rawPreviewFallback(rawOutput.Info, pixels.Bounds(), edge)
		if operation == "thumb" && fallback != "" {
			provenance.Fallback = fallback
			operation = "decode"
			pixels = nil
			if err := rawOutput.Close(); err != nil {
				return Preview{}, err
			}
			rawOutput, err = t.rawOperation(ctx, file, operation)
			if err != nil {
				return Preview{}, err
			}
			pixels = rawOutput.Pixels
		}
		raw := rawOutput.Info
		provenance.Raw, provenance.Method = raw, "embedded"
		provenance.Recipe = "libraw-go-" + RawVersion + "-inprocess-embedded-preview-orientation-v4"
		if operation == "decode" {
			provenance.Method, provenance.CropMappingKnown = "decoded", true
			provenance.Recipe = "libraw-go-" + RawVersion + "-inprocess-calibrated-bayer-srgb-zero-ev-v4"
		}
		if raw.Orientation != 0 {
			provenance.OrientationBasis = raw.OrientationSource
			provenance.Orientation = raw.Orientation
			provenance.OrientationKnown = true
		} else if operation == "thumb" {
			provenance.Orientation = 1
			provenance.OrientationKnown = false
			provenance.OrientationBasis = "embedded orientation unavailable; stored pixels preserved"
		}
		a, b := pixels.Bounds().Dx()*raw.ActiveHeight, pixels.Bounds().Dy()*raw.ActiveWidth
		provenance.DifferentAspect = a != b && abs(a-b)*100 > max(a, b)*2
	}
	if meta.Assumed && provenance.OrientationBasis == "EXIF IFD0" {
		provenance.OrientationBasis = "assumed identity (no EXIF orientation)"
	}
	if override != 0 {
		provenance.Orientation = override
		provenance.OrientationBasis = "catalog orientation override"
		provenance.OrientationKnown = true
		provenance.CatalogOrientation = override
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
	if err := sourceUnchanged(file, before); err != nil {
		return Preview{}, err
	}
	provenance.Width, provenance.Height = width, height
	return Preview{JPEG: output.Bytes(), Metadata: meta, Provenance: provenance}, nil
}

func rawPreviewFallback(raw RawInfo, bounds image.Rectangle, edge int) string {
	if max(bounds.Dx(), bounds.Dy()) < edge {
		return "embedded preview smaller than requested edge"
	}
	// Sensor EXIF is not evidence about embedded JPEG pixels. Decode the sensor
	// instead when it needs a transform and calibrated rendering is available.
	if raw.Orientation == 0 && raw.SensorOrientation > 1 && raw.Capabilities.Render.Available {
		return "embedded preview orientation unverified; using verified sensor orientation"
	}
	return ""
}

func validDimensions(width, height int) bool {
	return width > 0 && height > 0 && width <= 32768 && height <= 32768 && int64(width)*int64(height) <= MaxPixels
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
