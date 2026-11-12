package imaging

import (
	"bytes"
	"context"
	"encoding/json"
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

	"piclib/internal/metadata"
	"piclib/internal/worker"
)

const MaxPixels = 64_000_000

type RawInfo struct {
	Protocol          int                  `json:"protocol"`
	Decoder           string               `json:"decoder"`
	DecoderVersion    string               `json:"decoderVersion"`
	Layout            string               `json:"layout"`
	Capabilities      libraw.Capabilities  `json:"capabilities"`
	Diagnostics       []libraw.Diagnostic  `json:"diagnostics"`
	Calibration       libraw.Calibration   `json:"calibration"`
	CameraID          libraw.Value[string] `json:"cameraId"`
	CaptureMode       libraw.Value[string] `json:"captureMode"`
	Geometry          libraw.Geometry      `json:"geometry"`
	ErrorMessage      string               `json:"error"`
	Code              string               `json:"code"`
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
	Width             int                  `json:"width"`
	Height            int                  `json:"height"`
	Kind              string               `json:"kind"`
	Length            int                  `json:"length"`
}

type DecodeError struct{ Code, Message string }

func (e *DecodeError) Error() string                   { return e.Code + ": " + e.Message }
func (e *DecodeError) DecodeFailure() (string, string) { return e.Code, e.Message }

type Provenance struct {
	Format           string  `json:"format"`
	Method           string  `json:"method"`
	Recipe           string  `json:"recipe"`
	Orientation      int     `json:"orientation"`
	OrientationBasis string  `json:"orientationBasis"`
	OrientationKnown bool    `json:"orientationKnown"`
	InputWidth       int     `json:"inputWidth"`
	InputHeight      int     `json:"inputHeight"`
	Width            int     `json:"width"`
	Height           int     `json:"height"`
	CropMappingKnown bool    `json:"cropMappingKnown"`
	DifferentAspect  bool    `json:"differentAspect"`
	Fallback         string  `json:"fallback"`
	Raw              RawInfo `json:"raw"`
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
	Supervisor *worker.Supervisor
	Metadata   metadata.Reader
}

func New() (*Tools, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	supervisor := worker.New()
	return &Tools{Supervisor: supervisor,
		Metadata: metadata.Reader{Executable: executable, Supervisor: supervisor}}, nil
}

func (t *Tools) runRAW(ctx context.Context, file *os.File, operation string) (RawInfo, []byte, error) {
	// Opening /dev/fd/3 on macOS shares the inherited descriptor's file offset.
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return RawInfo{}, nil, fmt.Errorf("rewind ORF input: %w", err)
	}
	if t.Supervisor == nil || t.Metadata.Executable == "" {
		return RawInfo{}, nil, fmt.Errorf("ORF processing requires a Piclib executable and supervisor")
	}
	data, err := t.Supervisor.Run(ctx, t.Metadata.Executable,
		[]string{RawWorkerArgument, operation}, file, MaxPixels*3+(16<<10)+1)
	if err != nil {
		return RawInfo{}, nil, err
	}
	return decodeRAWResponse(data)
}

func decodeRAWResponse(data []byte) (RawInfo, []byte, error) {
	line, payload, ok := bytes.Cut(data, []byte{'\n'})
	if !ok || len(line) > 16<<10 {
		return RawInfo{}, nil, fmt.Errorf("invalid worker protocol header")
	}
	var info RawInfo
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&info); err != nil || info.Protocol != 2 || decoder.Decode(new(any)) != io.EOF {
		return RawInfo{}, nil, fmt.Errorf("invalid worker protocol response: %v", err)
	}
	if info.Decoder != RawModule || info.DecoderVersion != RawVersion {
		return info, nil, fmt.Errorf("ORF worker decoder/version differs from pinned libraw-go")
	}
	if info.Length != len(payload) || info.Length < 0 {
		return info, nil, fmt.Errorf("worker payload length mismatch")
	}
	if (info.Code == "") != (info.ErrorMessage == "") || info.ErrorMessage != "" && len(payload) != 0 {
		return info, nil, fmt.Errorf("invalid ORF worker error response")
	}
	if info.ErrorMessage != "" {
		return info, nil, &DecodeError{Code: info.Code, Message: info.ErrorMessage}
	}
	return info, payload, nil
}

func (t *Tools) Identify(ctx context.Context, path string) (RawInfo, error) {
	file, err := openSource(path)
	if err != nil {
		return RawInfo{}, err
	}
	defer file.Close()
	info, _, err := t.runRAW(ctx, file, "identify")
	return info, err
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

func (t *Tools) readMetadata(ctx context.Context, file *os.File) (metadata.Result, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return metadata.Result{}, fmt.Errorf("rewind metadata input: %w", err)
	}
	return t.Metadata.ReadFile(ctx, file)
}

// ReadFileInfo inspects an already-open source without closing it. Callers must
// serialize operations on a shared descriptor, including inherited worker offsets.
func (t *Tools) ReadFileInfo(ctx context.Context, file *os.File) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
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
		raw, _, err := t.runRAW(ctx, file, "identify")
		if err != nil {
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
	meta, metadataErr := t.readMetadata(ctx, file)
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

// RenderFile renders an already-open source without closing it. The descriptor
// must not be used concurrently by other readers while workers share its offset.
func (t *Tools) RenderFile(ctx context.Context, file *os.File, edge int, forceDecode bool) (Preview, error) {
	if edge < 32 || edge > 4096 {
		return Preview{}, fmt.Errorf("preview edge must be between 32 and 4096 pixels")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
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
	meta, err := t.readMetadata(ctx, file)
	if err != nil {
		return Preview{}, err
	}
	provenance := Provenance{Orientation: meta.Orientation, OrientationBasis: "EXIF IFD0", OrientationKnown: !meta.Assumed}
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
		if forceDecode {
			operation = "decode"
		}
		raw, payload, err := t.runRAW(ctx, file, operation)
		var nativeError *DecodeError
		if errors.As(err, &nativeError) && nativeError.Code == "no_thumbnail" && !forceDecode {
			provenance.Fallback = nativeError.Error()
			operation = "decode"
			raw, payload, err = t.runRAW(ctx, file, operation)
		}
		if err != nil {
			return Preview{}, err
		}
		pixels, err = rawPixels(raw, payload)
		if err != nil {
			return Preview{}, err
		}
		if operation == "thumb" && max(pixels.Bounds().Dx(), pixels.Bounds().Dy()) < edge {
			provenance.Fallback = "embedded preview smaller than requested edge"
			operation = "decode"
			raw, payload, err = t.runRAW(ctx, file, operation)
			if err != nil {
				return Preview{}, err
			}
			pixels, err = rawPixels(raw, payload)
			if err != nil {
				return Preview{}, err
			}
		}
		provenance.Raw, provenance.Method = raw, "embedded"
		provenance.Recipe = "libraw-go-" + RawVersion + "-embedded-preview-orientation-v2"
		if operation == "decode" {
			provenance.Method, provenance.CropMappingKnown = "decoded", true
			provenance.Recipe = "libraw-go-" + RawVersion + "-calibrated-bayer-srgb-zero-ev-v2"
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

func validDimensions(width, height int) bool {
	return width > 0 && height > 0 && width <= 32768 && height <= 32768 && int64(width)*int64(height) <= MaxPixels
}

func rawPixels(info RawInfo, payload []byte) (image.Image, error) {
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
