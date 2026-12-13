package runtimehost

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/faceai"
)

type AIStatusDTO struct {
	Enabled     bool   `json:"enabled"`
	Recognition bool   `json:"recognition"`
	Revision    string `json:"revision"`
	Profile     string `json:"profile"`
	Ready       bool   `json:"ready"`
	Problem     string `json:"problem"`
	Analyses    int64  `json:"analyses"`
	Faces       int64  `json:"faces"`
	Embeddings  int64  `json:"embeddings"`
}
type AICommand struct {
	Action           string `json:"action"`
	ExpectedRevision string `json:"expectedRevision"`
	Enabled          bool   `json:"enabled"`
	Recognition      bool   `json:"recognition"`
	Consent          bool   `json:"consent"`
}
type AIQueueCommand struct {
	RequestID string   `json:"requestId"`
	Files     []string `json:"files"`
}
type AIReviewFaceDTO struct {
	ID             string  `json:"id"`
	PhotoID        string  `json:"photoId"`
	FileID         string  `json:"fileId"`
	SourceRevision string  `json:"sourceRevision"`
	Revision       string  `json:"revision"`
	Person         string  `json:"person"`
	Score          float64 `json:"score"`
}
type AIClusterDTO struct {
	Faces []string `json:"faces"`
}
type AIReviewDTO struct {
	Faces          []AIReviewFaceDTO `json:"faces"`
	Clusters       []AIClusterDTO    `json:"clusters"`
	More           bool              `json:"more"`
	NextAfter      string            `json:"nextAfter"`
	GalleryLimited bool              `json:"galleryLimited"`
}

func (h *Host) SetAI(service *faceai.Service) { h.ai = service }
func (l *listener) aiStatus(r *http.Request) (AIStatusDTO, error) {
	config, err := l.host.store.AIConfiguration(r.Context())
	if err != nil {
		return AIStatusDTO{}, err
	}
	stats, err := l.host.store.AIStats(r.Context())
	if err != nil {
		return AIStatusDTO{}, err
	}
	out := AIStatusDTO{Enabled: config.Enabled, Recognition: config.Recognition, Revision: strconv.FormatInt(config.Revision, 10), Profile: faceai.Profile, Analyses: stats.Analyses, Faces: stats.Faces, Embeddings: stats.Embeddings}
	if err := faceai.Verify(l.host.ai.Directory(), config.Recognition); err == nil {
		out.Ready = true
	} else if !os.IsNotExist(err) {
		out.Problem = "Optional CPU assets are unsupported, unsafe or damaged. Remove models and download again."
	}
	return out, nil
}
func (l *listener) aiRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.ai == nil || l.host.store == nil {
		problem(w, 503, "Local AI unavailable")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/ai/")
	if r.Method == "GET" && path == "status" && r.URL.RawQuery == "" {
		out, err := l.aiStatus(r)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		reply(w, 200, out)
		return
	}
	if r.Method == "GET" && path == "review" && len(r.URL.Query()) <= 1 && len(r.URL.Query()["after"]) <= 1 && (r.URL.RawQuery == "" || r.URL.Query().Has("after")) {
		review, err := l.host.ai.Review(r.Context(), r.URL.Query().Get("after"))
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out := AIReviewDTO{Faces: []AIReviewFaceDTO{}, Clusters: []AIClusterDTO{}, More: review.More, NextAfter: review.NextAfter, GalleryLimited: review.GalleryLimited}
		for _, f := range review.Faces {
			out.Faces = append(out.Faces, AIReviewFaceDTO{f.ID, f.PhotoID, f.FileID, f.SourceRevision, f.Revision, f.Person, f.Score})
		}
		for _, c := range review.Clusters {
			out.Clusters = append(out.Clusters, AIClusterDTO{c.Faces})
		}
		reply(w, 200, out)
		return
	}
	if r.Method != "POST" || r.URL.RawQuery != "" {
		problem(w, 404, "Local AI route not found")
		return
	}
	if path == "queue" {
		var in AIQueueCommand
		if !decode(w, r, &in) {
			return
		}
		ids := []catalog.ID{}
		for _, text := range in.Files {
			id, err := catalog.ParseID(text)
			if err != nil {
				problem(w, 400, "Invalid selected file")
				return
			}
			ids = append(ids, id)
		}
		jobs, err := l.host.ai.Queue(r.Context(), in.RequestID, ids)
		if err != nil {
			if errors.Is(err, catalog.ErrInvariant) {
				l.organizationProblem(w, err)
			} else {
				l.jobProblem(w, err)
			}
			return
		}
		out := JobList{Jobs: []JobDTO{}}
		for _, job := range jobs {
			out.Jobs = append(out.Jobs, jobDTO(job))
		}
		l.host.Invalidate()
		if l.host.jobs != nil {
			l.host.jobs.Notify()
		}
		reply(w, 200, out)
		return
	}
	if path == "settings" {
		var in AICommand
		if !decode(w, r, &in) {
			return
		}
		revision, err := jobRevision(in.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid AI settings revision")
			return
		}
		switch in.Action {
		case "download":
			if !in.Consent {
				problem(w, 400, "Explicit model/runtime download consent required")
				return
			}
			if in.Enabled {
				problem(w, 400, "Download does not implicitly enable analysis")
				return
			}
			config, e := l.host.store.AIConfiguration(r.Context())
			if e != nil {
				err = e
				break
			}
			if config.Revision != revision {
				err = catalog.ErrConflict
				break
			}
			err = l.host.ai.Install(r.Context(), in.Recognition, in.Consent)
		case "configure":
			if in.Enabled && !in.Consent {
				problem(w, 400, "Explicit biometric processing consent required")
				return
			}
			_, err = l.host.ai.Configure(r.Context(), revision, in.Enabled, in.Recognition)
		case "erase-embeddings", "erase-all":
			if !in.Consent {
				problem(w, 400, "Explicit erasure confirmation required")
				return
			}
			scope := "embeddings"
			if in.Action == "erase-all" {
				scope = "annotations"
			}
			_, err = l.host.ai.Erase(r.Context(), revision, scope)
		case "remove-models":
			if !in.Consent {
				problem(w, 400, "Explicit model removal confirmation required")
				return
			}
			_, err = l.host.ai.RemoveModels(r.Context(), revision)
		default:
			problem(w, 400, "Unknown AI settings action")
			return
		}
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		out, err := l.aiStatus(r)
		if err != nil {
			l.organizationProblem(w, err)
			return
		}
		l.host.Invalidate()
		reply(w, 200, out)
		return
	}
	problem(w, 404, "Local AI route not found")
}
