package faceai

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/scanning"
	"github.com/otuschhoff/piclib/internal/source"
)

type ReviewFace struct {
	ID             string  `json:"id"`
	PhotoID        string  `json:"photoId"`
	FileID         string  `json:"fileId"`
	SourceRevision string  `json:"sourceRevision"`
	Revision       string  `json:"revision"`
	Person         string  `json:"person"`
	Score          float64 `json:"score"`
}
type Cluster struct {
	Faces []string `json:"faces"`
}
type Review struct {
	Faces          []ReviewFace `json:"faces"`
	Clusters       []Cluster    `json:"clusters"`
	More           bool         `json:"more"`
	NextAfter      string       `json:"nextAfter"`
	GalleryLimited bool         `json:"galleryLimited"`
}
type candidate struct {
	face   catalog.AIFace
	photo  catalog.ID
	vector []float32
}

func (s *Service) candidates(ctx context.Context, state, after string) ([]candidate, bool, string, error) {
	rows, more, err := s.Store.AIFacesPage(ctx, Profile, state, after, 200)
	if err != nil {
		return nil, false, "", err
	}
	out := []candidate{}
	next := ""
	for _, f := range rows {
		next = f.ID
		if len(f.Embedding) == 0 {
			continue
		}
		file, err := s.Store.ObservedFile(ctx, f.File)
		if err != nil {
			return nil, false, "", err
		}
		if scanning.SourceRevision(file) != f.SourceRevision {
			continue
		}
		root, err := s.Store.AuthorizedRoot(ctx, file.RootID)
		if err != nil {
			return nil, false, "", err
		}
		signature, err := root.Source.Inspect(file.RelativePath)
		if err != nil {
			return nil, false, "", err
		}
		if !source.Matches(signature, file.Signature) {
			return nil, false, "", catalog.ErrConflict
		}
		vector, err := s.openVector(ctx, f)
		if err != nil {
			return nil, false, "", err
		}
		out = append(out, candidate{f, file.PhotoID, vector})
	}
	return out, more, next, nil
}
func (s *Service) Review(ctx context.Context, after string) (Review, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Review{Faces: []ReviewFace{}, Clusters: []Cluster{}}
	config, err := s.Store.AIConfiguration(ctx)
	if err != nil {
		return out, err
	}
	if !config.Enabled || !config.Recognition || config.Model != Profile {
		return out, fmt.Errorf("%w: enable local recognition to review biometric suggestions", catalog.ErrConflict)
	}
	unknown, more, next, err := s.candidates(ctx, "unknown", after)
	if err != nil {
		return out, err
	}
	gallery, limited, _, err := s.candidates(ctx, "confirmed", "")
	if err != nil {
		return out, err
	}
	out.More = more
	out.NextAfter = next
	out.GalleryLimited = limited
	for _, u := range unknown {
		bestByPerson := map[string]float64{}
		for _, g := range gallery {
			if g.face.Person == "" || g.face.File == u.face.File {
				continue
			}
			score, err := Cosine(u.vector, g.vector)
			if err != nil {
				return out, err
			}
			if previous, ok := bestByPerson[g.face.Person]; !ok || score > previous {
				bestByPerson[g.face.Person] = score
			}
		}
		type match struct {
			person string
			score  float64
		}
		matches := []match{}
		for person, score := range bestByPerson {
			matches = append(matches, match{person, score})
		}
		sort.Slice(matches, func(i, j int) bool {
			if matches[i].score == matches[j].score {
				return matches[i].person < matches[j].person
			}
			return matches[i].score > matches[j].score
		})
		person := ""
		score := 0.0
		if len(matches) > 0 && matches[0].score >= MatchThreshold && (len(matches) == 1 || matches[0].score-matches[1].score >= MatchMargin) {
			person = matches[0].person
			score = matches[0].score
		}
		out.Faces = append(out.Faces, ReviewFace{u.face.ID, string(u.photo), string(u.face.File), u.face.SourceRevision, strconv.FormatInt(u.face.Revision, 10), person, score})
	}
	for _, indices := range clusterCandidates(unknown) {
		if len(indices) < 2 {
			continue
		}
		cluster := Cluster{Faces: []string{}}
		for _, index := range indices {
			cluster.Faces = append(cluster.Faces, unknown[index].face.ID)
		}
		out.Clusters = append(out.Clusters, cluster)
	}
	return out, nil
}
func clusterCandidates(faces []candidate) [][]int {
	clusters := [][]int{}
	for i, face := range faces {
		placed := false
		for c, indices := range clusters {
			compatible := true
			for _, j := range indices {
				score, err := Cosine(face.vector, faces[j].vector)
				if err != nil || face.face.File == faces[j].face.File || score < MatchThreshold+MatchMargin {
					compatible = false
					break
				}
			}
			if compatible {
				clusters[c] = append(clusters[c], i)
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, []int{i})
		}
	}
	return clusters
}
