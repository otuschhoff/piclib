package faceai

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/jobs"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
)

const JobKind = "face-analysis-v1"
const MatchThreshold = 0.5
const MatchMargin = 0.08

type Analyzer interface {
	Analyze(context.Context, Request) (Response, error)
}
type Service struct {
	Store    *catalog.Store
	Scanner  *scanning.Service
	Library  string
	Runner   Analyzer
	mu       sync.Mutex
	keyMu    sync.Mutex
	assetsMu sync.Mutex
	active   map[string]context.CancelFunc
}

func (s *Service) Directory() string { return Directory(s.Library) }
func (s *Service) Install(ctx context.Context, recognition, consent bool) error {
	if !s.assetsMu.TryLock() {
		return catalog.ErrBusy
	}
	defer s.assetsMu.Unlock()
	return Install(ctx, s.Directory(), recognition, consent)
}
func (s *Service) Configure(ctx context.Context, expected int64, enabled, recognition bool) (catalog.AIConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if enabled {
		if err := Verify(s.Directory(), recognition); err != nil {
			return catalog.AIConfig{}, fmt.Errorf("%w: optional AI components not ready: %v", catalog.ErrConflict, err)
		}
	}
	config, err := s.Store.ConfigureAI(ctx, expected, enabled, recognition, Profile)
	if err == nil {
		s.cancelActive()
	}
	return config, err
}
func (s *Service) Erase(ctx context.Context, expected int64, scope string) (catalog.AIConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	config, err := s.Store.EraseAI(ctx, expected, scope)
	if err != nil {
		return config, err
	}
	s.cancelActive()
	path := filepath.Join(s.Library, "optional-ai", "embeddings.key")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return config, fmt.Errorf("biometric records erased but key removal failed: %w", err)
	}
	return config, nil
}
func (s *Service) RemoveModels(ctx context.Context, expected int64) (catalog.AIConfig, error) {
	s.assetsMu.Lock()
	defer s.assetsMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	config, err := s.Store.ConfigureAI(ctx, expected, false, false, Profile)
	if err != nil {
		return config, err
	}
	s.cancelActive()
	names := map[string]bool{}
	for _, asset := range Assets(true) {
		names[asset.Name] = true
	}
	for name := range runtimeFiles {
		names[name] = true
	}
	for name := range names {
		path := filepath.Join(s.Directory(), name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return config, err
		}
		if !info.Mode().IsRegular() {
			return config, fmt.Errorf("refusing nonregular optional AI component")
		}
		if err := os.Remove(path); err != nil {
			return config, err
		}
	}
	return config, nil
}
func (s *Service) Queue(ctx context.Context, requestID string, ids []catalog.ID) ([]catalog.Job, error) {
	id, err := uuid.Parse(requestID)
	if err != nil || id.String() != requestID || len(ids) < 1 || len(ids) > 200 {
		return nil, catalog.ErrInvariant
	}
	config, err := s.Store.AIConfiguration(ctx)
	if err != nil {
		return nil, err
	}
	if !config.Enabled || config.Model != Profile {
		return nil, fmt.Errorf("%w: local AI is not enabled for this model", catalog.ErrInvariant)
	}
	if s.Scanner == nil {
		return nil, fmt.Errorf("production preview service unavailable")
	}
	if err := Verify(s.Directory(), config.Recognition); err != nil {
		return nil, err
	}
	seen := map[catalog.ID]bool{}
	byRoot := map[catalog.ID][]catalog.JobItem{}
	grants := map[catalog.ID]catalog.AuthorizedRoot{}
	for _, id := range ids {
		if seen[id] {
			return nil, catalog.ErrInvariant
		}
		seen[id] = true
		f, err := s.Store.ObservedFile(ctx, id)
		if err != nil {
			return nil, err
		}
		photo, err := s.Store.Photo(ctx, f.PhotoID)
		if err != nil {
			return nil, err
		}
		root, err := s.Store.AuthorizedRoot(ctx, f.RootID)
		if err != nil {
			return nil, err
		}
		if photo.Deleted || f.Status != "present" || !root.Active {
			return nil, catalog.ErrConflict
		}
		signature, err := root.Source.Inspect(f.RelativePath)
		if err != nil {
			return nil, err
		}
		if !source.Matches(signature, f.Signature) {
			return nil, catalog.ErrConflict
		}
		grants[root.ID] = root
		byRoot[root.ID] = append(byRoot[root.ID], catalog.JobItem{Path: string(f.ID) + "/" + scanning.SourceRevision(f), Signature: f.Signature})
	}
	roots := make([]catalog.ID, 0, len(byRoot))
	for root := range byRoot {
		roots = append(roots, root)
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i] < roots[j] })
	result := []catalog.Job{}
	for _, rootID := range roots {
		items := byRoot[rootID]
		sort.Slice(items, func(i, j int) bool { return items[i].Path < items[j].Path })
		type observation struct {
			Path      string
			Signature source.Signature
		}
		observations := make([]observation, 0, len(items))
		for _, item := range items {
			observations = append(observations, observation{item.Path, item.Signature})
		}
		data, err := json.Marshal(struct {
			Model    string
			Revision int64
			Items    []observation
		}{config.Model, config.Revision, observations})
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		root := grants[rootID]
		jobID, err := s.Store.CreateJob(ctx, catalog.Job{Key: fmt.Sprintf("ai:%d:%s:%s", config.Revision, requestID, rootID), Intent: hex.EncodeToString(sum[:]), Kind: JobKind, Pool: "inference", RootID: rootID, RootRevision: root.Revision}, items)
		if err != nil {
			return nil, err
		}
		job, err := s.Store.Job(ctx, jobID)
		if err != nil {
			return nil, err
		}
		result = append(result, job)
	}
	return result, nil
}
func (s *Service) Handler() jobs.Handler {
	return jobs.Handler{Kind: JobKind, Pool: "inference", Timeout: 90 * time.Second, Run: func(ctx context.Context, root source.Root, item catalog.JobItem, _ func(int64) error) (source.Result, error) {
		return s.analyze(ctx, root, item)
	}}
}
func (s *Service) analyze(ctx context.Context, root source.Root, item catalog.JobItem) (source.Result, error) {
	var result source.Result
	job, err := s.Store.Job(ctx, item.JobID)
	if err != nil {
		return result, err
	}
	parts := strings.Split(job.Key, ":")
	if len(parts) != 4 || parts[0] != "ai" {
		return result, &source.Failure{Code: "ai_invalid_job"}
	}
	revision, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return result, &source.Failure{Code: "ai_invalid_job"}
	}
	ctx, config, release, err := s.beginAnalysis(ctx, revision)
	if err != nil {
		return result, err
	}
	defer release()
	fileParts := strings.Split(item.Path, "/")
	if len(fileParts) != 2 {
		return result, &source.Failure{Code: "ai_invalid_job"}
	}
	fileID, err := catalog.ParseID(fileParts[0])
	if err != nil {
		return result, &source.Failure{Code: "ai_invalid_job"}
	}
	f, err := s.Store.ObservedFile(ctx, fileID)
	if err != nil {
		return result, err
	}
	grant, err := s.Store.AuthorizedRoot(ctx, f.RootID)
	if err != nil {
		return result, err
	}
	if f.RootID != job.RootID || grant.Revision != job.RootRevision || !grant.Active || f.Status != "present" || !source.Matches(item.Signature, f.Signature) || scanning.SourceRevision(f) != fileParts[1] {
		return result, &source.Failure{Code: "ai_source_changed"}
	}
	if err := root.Available(); err != nil {
		return result, err
	}
	preview, err := s.Scanner.Preview(ctx, f.ID, fileParts[1])
	if err != nil {
		return result, err
	}
	if preview.Offline {
		return result, &source.Failure{Code: "ai_source_offline"}
	}
	p, basis, err := geometry.PreviewBasis(preview.Provenance)
	if err != nil {
		return result, err
	}
	runner := s.Runner
	if runner == nil {
		runner = Process{Directory: s.Directory()}
	}
	response, err := runner.Analyze(ctx, Request{JPEG: preview.JPEG, Recognition: config.Recognition})
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, &source.Failure{Code: "ai_inference_failed"}
	}
	if response.Width != p.Width || response.Height != p.Height || len(response.Faces) > MaxFaces {
		return result, &source.Failure{Code: "ai_invalid_result"}
	}
	provenance, err := json.Marshal(struct {
		Profile    string          `json:"profile"`
		Detector   string          `json:"detector"`
		Recognizer string          `json:"recognizer"`
		Preview    json.RawMessage `json:"preview"`
	}{Profile, detector.SHA256, func() string {
		if config.Recognition {
			return recognizer.SHA256
		}
		return ""
	}(), json.RawMessage(preview.Provenance)})
	if err != nil {
		return result, err
	}
	analysis := catalog.AIAnalysis{File: f.ID, SourceRevision: fileParts[1], Model: Profile, Basis: basis, Provenance: string(provenance), ConfigRevision: config.Revision, Root: grant.ID, RootRevision: grant.Revision, Signature: f.Signature, Detections: []catalog.AIDetection{}}
	for _, face := range response.Faces {
		if err := face.Region.Validate(); err != nil {
			return result, &source.Failure{Code: "ai_invalid_result"}
		}
		if !finite(face.Confidence) || face.Confidence < DetectionThreshold || face.Confidence > 1 {
			return result, &source.Failure{Code: "ai_invalid_result"}
		}
		identity, err := json.Marshal(struct {
			Profile               string
			File                  catalog.ID
			SourceRevision, Basis string
			Region                geometry.Rect
		}{Profile, f.ID, fileParts[1], basis, face.Region})
		if err != nil {
			return result, err
		}
		id := uuid.NewSHA1(uuid.NameSpaceOID, identity).String()
		d := catalog.AIDetection{ID: id, Region: face.Region, Confidence: face.Confidence}
		if config.Recognition {
			if _, err := Cosine(face.Embedding, face.Embedding); err != nil {
				return result, &source.Failure{Code: "ai_invalid_result"}
			}
			d.Embedding, err = s.seal(ctx, id, fileParts[1], face.Embedding)
			if err != nil {
				return result, err
			}
		} else if len(face.Embedding) > 0 {
			return result, &source.Failure{Code: "ai_unrequested_recognition"}
		}
		analysis.Detections = append(analysis.Detections, d)
	}
	// Recheck actual bytes/signature after inference, not just cached preview metadata.
	if err := root.Available(); err != nil {
		return result, err
	}
	signature, err := root.Inspect(f.RelativePath)
	if err != nil {
		return result, err
	}
	if !source.Matches(signature, f.Signature) {
		return result, &source.Failure{Code: "ai_source_changed"}
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := s.Store.CommitAIAnalysis(ctx, analysis); err != nil {
		return result, err
	}
	return source.Result{SHA256: f.SHA256, Bytes: f.Signature.Size}, nil
}

func (s *Service) cancelActive() {
	for _, cancel := range s.active {
		cancel()
	}
}
func (s *Service) beginAnalysis(ctx context.Context, revision int64) (context.Context, catalog.AIConfig, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	config, err := s.Store.AIConfiguration(ctx)
	if err != nil {
		return ctx, config, nil, err
	}
	if !config.Enabled || config.Model != Profile || config.Revision != revision {
		return ctx, config, nil, &source.Failure{Code: "ai_configuration_changed"}
	}
	child, cancel := context.WithCancel(ctx)
	id := uuid.NewString()
	if s.active == nil {
		s.active = make(map[string]context.CancelFunc)
	}
	s.active[id] = cancel
	return child, config, func() { cancel(); s.mu.Lock(); delete(s.active, id); s.mu.Unlock() }, nil
}

func (s *Service) key(ctx context.Context, create bool) ([]byte, error) {
	path := filepath.Join(s.Library, "optional-ai", "embeddings.key")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) && create {
		stats, err := s.Store.AIStats(ctx)
		if err != nil {
			return nil, err
		}
		if stats.Embeddings != 0 {
			return nil, fmt.Errorf("biometric key missing; erase embeddings before reanalysis")
		}
		if err := privateDir(filepath.Dir(path)); err != nil {
			return nil, err
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		file, err := os.CreateTemp(filepath.Dir(path), ".key-")
		if err != nil {
			return nil, err
		}
		_, writeErr := file.Write(key)
		if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
			return nil, errors.Join(err, os.Remove(file.Name()))
		}
		if err := os.Rename(file.Name(), path); err != nil {
			return nil, errors.Join(err, os.Remove(file.Name()))
		}
		return key, nil
	}
	if err != nil {
		return nil, fmt.Errorf("biometric key unavailable")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
		return nil, fmt.Errorf("unsafe biometric key")
	}
	return os.ReadFile(path)
}
func (s *Service) seal(ctx context.Context, id, sourceRevision string, vector []float32) ([]byte, error) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	key, err := s.key(ctx, true)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, 128*4)
	for i, v := range vector {
		binary.LittleEndian.PutUint32(plain[4*i:], math.Float32bits(v))
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, []byte(Profile+":"+id+":"+sourceRevision)), nil
}
func (s *Service) openVector(ctx context.Context, f catalog.AIFace) ([]float32, error) {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	key, err := s.key(ctx, false)
	if err != nil {
		return nil, err
	}
	return decodeVector(key, f)
}
func decodeVector(key []byte, f catalog.AIFace) ([]float32, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(f.Embedding) != gcm.NonceSize()+gcm.Overhead()+512 {
		return nil, fmt.Errorf("invalid encrypted biometric record")
	}
	plain, err := gcm.Open(nil, f.Embedding[:gcm.NonceSize()], f.Embedding[gcm.NonceSize():], []byte(f.Model+":"+f.ID+":"+f.SourceRevision))
	if err != nil {
		return nil, fmt.Errorf("biometric record authentication failed")
	}
	vector := make([]float32, 128)
	for i := range vector {
		vector[i] = math.Float32frombits(binary.LittleEndian.Uint32(plain[4*i:]))
	}
	if _, err := Cosine(vector, vector); err != nil {
		return nil, err
	}
	return vector, nil
}
