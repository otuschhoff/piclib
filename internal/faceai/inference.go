package faceai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"path/filepath"
	"sort"

	ort "github.com/benedoc-inc/onnxer/onnxruntime"
	"github.com/otuschhoff/piclib/internal/geometry"
)

const MaxFaces = 32
const DetectionThreshold = 0.9

type Point struct{ X, Y float64 }
type Detection struct {
	Region     geometry.Rect `json:"region"`
	Confidence float64       `json:"confidence"`
	Landmarks  [5]Point      `json:"landmarks"`
	Embedding  []float32     `json:"embedding,omitempty"`
}
type Request struct {
	JPEG        []byte `json:"jpeg"`
	Recognition bool   `json:"recognition"`
}
type Response struct {
	Width  int         `json:"width"`
	Height int         `json:"height"`
	Faces  []Detection `json:"faces"`
}
type Network struct {
	runtime              *ort.Runtime
	env                  *ort.Env
	detector, recognizer *ort.Session
}

func Open(dir string, recognition bool) (net *Network, result error) {
	if err := Verify(dir, recognition); err != nil {
		return nil, err
	}
	r, err := ort.NewRuntime(filepath.Join(dir, "libonnxruntime.1.24.4.dylib"), 24)
	if err != nil {
		return nil, cleanModelError(err)
	}
	n := &Network{runtime: r}
	defer func() {
		if result != nil {
			result = errors.Join(result, n.Close())
		}
	}()
	n.env, err = r.NewEnv("piclib-local-face", ort.LoggingLevelFatal)
	if err != nil {
		return nil, cleanModelError(err)
	}
	if err := n.env.DisableTelemetry(); err != nil {
		return nil, fmt.Errorf("cannot disable inference telemetry")
	}
	off := false
	options := &ort.SessionOptions{IntraOpNumThreads: 1, InterOpNumThreads: 1, GraphOptimization: ort.GraphOptimizationAll, CpuMemArena: &off, MemPattern: &off}
	n.detector, err = r.NewSession(n.env, filepath.Join(dir, detector.Name), options)
	if err != nil {
		return nil, cleanModelError(err)
	}
	if recognition {
		n.recognizer, err = r.NewSession(n.env, filepath.Join(dir, recognizer.Name), options)
		if err != nil {
			return nil, cleanModelError(err)
		}
	}
	return n, nil
}
func (n *Network) Close() error {
	if n.recognizer != nil {
		n.recognizer.Close()
	}
	if n.detector != nil {
		n.detector.Close()
	}
	if n.env != nil {
		n.env.Close()
	}
	if n.runtime != nil {
		return n.runtime.Close()
	}
	return nil
}
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func (n *Network) run(ctx context.Context, s *ort.Session, data []float32, shape []int64) (map[string][]float32, error) {
	input, err := ort.NewTensorValue(n.runtime, data, shape)
	if err != nil {
		return nil, cleanModelError(err)
	}
	defer input.Close()
	if len(s.InputNames()) != 1 {
		return nil, fmt.Errorf("unexpected model input contract")
	}
	outputs, err := s.Run(ctx, map[string]*ort.Value{s.InputNames()[0]: input})
	if err != nil {
		return nil, cleanModelError(err)
	}
	defer func() {
		for _, output := range outputs {
			output.Close()
		}
	}()
	result := map[string][]float32{}
	for name, output := range outputs {
		values, _, err := ort.GetTensorData[float32](output)
		if err != nil {
			return nil, cleanModelError(err)
		}
		if len(values) > 640*640*16 {
			return nil, fmt.Errorf("model output budget exceeded")
		}
		for _, v := range values {
			if !finite(float64(v)) {
				return nil, fmt.Errorf("nonfinite model output")
			}
		}
		result[name] = values
	}
	return result, nil
}

func (n *Network) Analyze(ctx context.Context, request Request) (Response, error) {
	result := Response{Faces: []Detection{}}
	if len(request.JPEG) == 0 || len(request.JPEG) > 8<<20 {
		return result, fmt.Errorf("preview byte budget exceeded")
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(request.JPEG))
	if err != nil {
		return result, fmt.Errorf("invalid JPEG preview")
	}
	if config.Width < 1 || config.Height < 1 || config.Width > 1350 || config.Height > 1350 {
		return result, fmt.Errorf("preview pixel budget exceeded")
	}
	if request.Recognition && n.recognizer == nil {
		return result, fmt.Errorf("recognition model is not enabled")
	}
	img, err := jpeg.Decode(bytes.NewReader(request.JPEG))
	if err != nil {
		return result, fmt.Errorf("invalid JPEG preview")
	}
	result.Width, result.Height = config.Width, config.Height
	const edge = 640
	scale := math.Min(float64(edge)/float64(config.Width), float64(edge)/float64(config.Height))
	width, height := int(math.Round(float64(config.Width)*scale)), int(math.Round(float64(config.Height)*scale))
	input := make([]float32, 3*edge*edge)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			c := sample(img, (float64(x)+0.5)/scale-0.5, (float64(y)+0.5)/scale-0.5)
			i := y*edge + x
			input[i] = float32(c[2])
			input[edge*edge+i] = float32(c[1])
			input[2*edge*edge+i] = float32(c[0])
		}
	}
	outputs, err := n.run(ctx, n.detector, input, []int64{1, 3, edge, edge})
	if err != nil {
		return result, err
	}
	var candidates []Detection
	for _, stride := range []int{8, 16, 32} {
		grid := edge / stride
		count := grid * grid
		cls, obj, box, kps := outputs[fmt.Sprintf("cls_%d", stride)], outputs[fmt.Sprintf("obj_%d", stride)], outputs[fmt.Sprintf("bbox_%d", stride)], outputs[fmt.Sprintf("kps_%d", stride)]
		if len(cls) != count || len(obj) != count || len(box) != 4*count || len(kps) != 10*count {
			return result, fmt.Errorf("unexpected detector output contract")
		}
		for i := 0; i < count; i++ {
			score := math.Sqrt(math.Max(0, math.Min(1, float64(cls[i]))) * math.Max(0, math.Min(1, float64(obj[i]))))
			if score < DetectionThreshold {
				continue
			}
			cx := (float64(i%grid) + float64(box[i*4])) * float64(stride) / scale
			cy := (float64(i/grid) + float64(box[i*4+1])) * float64(stride) / scale
			w := math.Exp(float64(box[i*4+2])) * float64(stride) / scale
			h := math.Exp(float64(box[i*4+3])) * float64(stride) / scale
			left, top := math.Max(0, cx-w/2), math.Max(0, cy-h/2)
			right, bottom := math.Min(float64(config.Width), cx+w/2), math.Min(float64(config.Height), cy+h/2)
			d := Detection{Region: geometry.Rect{X: left / float64(config.Width), Y: top / float64(config.Height), W: (right - left) / float64(config.Width), H: (bottom - top) / float64(config.Height)}, Confidence: score}
			if err := d.Region.Validate(); err != nil {
				continue
			}
			for j := 0; j < 5; j++ {
				d.Landmarks[j] = Point{(float64(kps[i*10+j*2]) + float64(i%grid)) * float64(stride) / scale, (float64(kps[i*10+j*2+1]) + float64(i/grid)) * float64(stride) / scale}
			}
			candidates = append(candidates, d)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Confidence > candidates[j].Confidence })
	for _, candidate := range candidates {
		overlap := false
		for _, kept := range result.Faces {
			if iou(candidate.Region, kept.Region) > 0.3 {
				overlap = true
				break
			}
		}
		if overlap {
			continue
		}
		if len(result.Faces) == MaxFaces {
			return Response{}, fmt.Errorf("face count budget exceeded; narrow the source image")
		}
		if err := ctx.Err(); err != nil {
			return Response{}, err
		}
		if request.Recognition {
			aligned, err := align(img, candidate.Landmarks)
			if err != nil {
				return Response{}, err
			}
			outputs, err := n.run(ctx, n.recognizer, aligned, []int64{1, 3, 112, 112})
			if err != nil {
				return Response{}, err
			}
			if len(outputs) != 1 {
				return Response{}, fmt.Errorf("unexpected recognizer output contract")
			}
			for _, values := range outputs {
				if len(values) != 128 {
					return Response{}, fmt.Errorf("unexpected embedding dimension")
				}
				var norm float64
				for _, v := range values {
					norm += float64(v) * float64(v)
				}
				if norm < 1e-12 || !finite(norm) {
					return Response{}, fmt.Errorf("invalid embedding norm")
				}
				candidate.Embedding = make([]float32, 128)
				for i, v := range values {
					candidate.Embedding[i] = float32(float64(v) / math.Sqrt(norm))
				}
			}
		}
		result.Faces = append(result.Faces, candidate)
	}
	return result, nil
}

func iou(a, b geometry.Rect) float64 {
	intersection := math.Max(0, math.Min(a.X+a.W, b.X+b.W)-math.Max(a.X, b.X)) * math.Max(0, math.Min(a.Y+a.H, b.Y+b.H)-math.Max(a.Y, b.Y))
	return intersection / (a.W*a.H + b.W*b.H - intersection)
}
func sample(img image.Image, x, y float64) [3]float64 {
	var result [3]float64
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	fx, fy := x-float64(x0), y-float64(y0)
	for j := 0; j < 2; j++ {
		for i := 0; i < 2; i++ {
			px, py := x0+i, y0+j
			if !image.Pt(px, py).In(img.Bounds()) {
				continue
			}
			c := color.NRGBAModel.Convert(img.At(px, py)).(color.NRGBA)
			weight := []float64{1 - fx, fx}[i] * []float64{1 - fy, fy}[j]
			result[0] += weight * float64(c.R)
			result[1] += weight * float64(c.G)
			result[2] += weight * float64(c.B)
		}
	}
	return result
}

// Fit a similarity transform from the five landmarks to SFace's canonical crop.
func align(img image.Image, points [5]Point) ([]float32, error) {
	target := [5]Point{{38.2946, 51.6963}, {73.5318, 51.5014}, {56.0252, 71.7366}, {41.5493, 92.3655}, {70.7299, 92.2041}}
	var sx, sy, tx, ty float64
	for i, p := range points {
		if !finite(p.X) || !finite(p.Y) {
			return nil, fmt.Errorf("invalid face landmarks")
		}
		sx += p.X / 5
		sy += p.Y / 5
		tx += target[i].X / 5
		ty += target[i].Y / 5
	}
	var denominator, a, b float64
	for i, p := range points {
		x, y := p.X-sx, p.Y-sy
		u, v := target[i].X-tx, target[i].Y-ty
		denominator += x*x + y*y
		a += x*u + y*v
		b += x*v - y*u
	}
	if denominator < 1e-6 {
		return nil, fmt.Errorf("degenerate face landmarks")
	}
	a /= denominator
	b /= denominator
	determinant := a*a + b*b
	if determinant < 1e-12 {
		return nil, fmt.Errorf("degenerate face alignment")
	}
	dx, dy := tx-a*sx+b*sy, ty-b*sx-a*sy
	data := make([]float32, 3*112*112)
	for y := 0; y < 112; y++ {
		for x := 0; x < 112; x++ {
			u, v := float64(x)-dx, float64(y)-dy
			c := sample(img, (a*u+b*v)/determinant, (-b*u+a*v)/determinant)
			for channel := 0; channel < 3; channel++ {
				data[channel*112*112+y*112+x] = float32(c[channel])
			}
		}
	}
	return data, nil
}

func Cosine(a, b []float32) (float64, error) {
	if len(a) != 128 || len(b) != 128 {
		return 0, fmt.Errorf("incompatible model vectors")
	}
	var dot, aa, bb float64
	for i, x := range a {
		y := b[i]
		if !finite(float64(x)) || !finite(float64(y)) {
			return 0, fmt.Errorf("nonfinite model vector")
		}
		dot += float64(x) * float64(y)
		aa += float64(x) * float64(x)
		bb += float64(y) * float64(y)
	}
	if aa < 1e-12 || bb < 1e-12 {
		return 0, fmt.Errorf("empty model vector")
	}
	return math.Max(-1, math.Min(1, dot/math.Sqrt(aa*bb))), nil
}
