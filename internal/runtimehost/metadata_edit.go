package runtimehost

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/geography"
)

type MetadataDate struct {
	Original      string `json:"original"`
	Local         string `json:"local"`
	Precision     string `json:"precision"`
	OffsetMinutes *int64 `json:"offsetMinutes"`
	Zone          string `json:"zone"`
	Ambiguity     string `json:"ambiguity"`
}
type MetadataLocation struct {
	Latitude         *float64 `json:"latitude"`
	Longitude        *float64 `json:"longitude"`
	Altitude         *float64 `json:"altitude"`
	Country          string   `json:"country"`
	City             string   `json:"city"`
	Place            string   `json:"place"`
	PlaceProvider    string   `json:"placeProvider"`
	PlaceAttribution string   `json:"placeAttribution"`
}

func (m MetadataLocation) catalogLocation() catalog.Location {
	return catalog.Location{
		Latitude: m.Latitude, Longitude: m.Longitude, Altitude: m.Altitude,
		Country: m.Country, City: m.City, Place: m.Place,
		PlaceProvider: m.PlaceProvider, PlaceAttribution: m.PlaceAttribution,
	}
}

type MetadataCommand struct {
	ExpectedPolicyRevision string            `json:"expectedPolicyRevision"`
	ExpectedRevision       string            `json:"expectedRevision"`
	Description            *string           `json:"description"`
	Date                   *MetadataDate     `json:"date"`
	Tags                   *[]string         `json:"tags"`
	Rating                 *int64            `json:"rating"`
	Location               *MetadataLocation `json:"location"`
	Clear                  []string          `json:"clear"`
}
type ProvenanceDTO struct {
	ID             string   `json:"id"`
	Value          string   `json:"value"`
	SourceKind     string   `json:"sourceKind"`
	SourceRef      string   `json:"sourceRef"`
	SourceRevision string   `json:"sourceRevision"`
	Version        string   `json:"version"`
	Representation string   `json:"representation"`
	Accepted       bool     `json:"accepted"`
	CreatedAt      string   `json:"createdAt"`
	Confidence     *float64 `json:"confidence"`
}
type MetadataFieldDTO struct {
	Confidence     *float64        `json:"confidence"`
	Name           string          `json:"name"`
	Value          string          `json:"value"`
	Issue          string          `json:"issue"`
	HistoryMore    bool            `json:"historyMore"`
	History        []ProvenanceDTO `json:"history"`
	Conflicts      []ProvenanceDTO `json:"conflicts"`
	SourceKind     string          `json:"sourceKind"`
	SourceRef      string          `json:"sourceRef"`
	SourceRevision string          `json:"sourceRevision"`
}
type MetadataResult struct {
	PhotoID             string             `json:"photoId"`
	Revision            string             `json:"revision"`
	Description         string             `json:"description"`
	Timezone            string             `json:"timezone"`
	PolicyRevision      string             `json:"policyRevision"`
	CatalogRevision     string             `json:"catalogRevision"`
	Date                *MetadataDate      `json:"date"`
	DateUTC             string             `json:"dateUTC"`
	DateIssue           string             `json:"dateIssue"`
	AssumedUTC          bool               `json:"assumedUTC"`
	Tags                []string           `json:"tags"`
	Rating              *int64             `json:"rating"`
	Location            *MetadataLocation  `json:"location"`
	ApproximateLocation string             `json:"approximateLocation"`
	Fields              []MetadataFieldDTO `json:"fields"`
}

func provenanceDTO(m catalog.Metadata) ProvenanceDTO {
	var v, r string
	if m.Subject.Version != nil {
		v = string(*m.Subject.Version)
	}
	if m.Subject.Representation != nil {
		r = string(*m.Subject.Representation)
	}
	return ProvenanceDTO{strconv.FormatInt(m.ID, 10), string(m.Value), m.SourceKind, m.SourceRef, m.SourceRevision, v, r, m.Accepted, m.CreatedAt, m.Confidence}
}
func dateDTO(input catalog.DateInput) *MetadataDate {
	out := &MetadataDate{Original: input.Original, Local: input.Local, Precision: input.Precision, Zone: input.Zone, Ambiguity: input.Ambiguity}
	if input.OffsetMinutes != nil {
		v := int64(*input.OffsetMinutes)
		out.OffsetMinutes = &v
	}
	return out
}
func metadataDTO(view catalog.MetadataView) MetadataResult {
	out := MetadataResult{PhotoID: string(view.Photo.ID), Revision: strconv.FormatInt(view.Photo.Revision, 10), Description: view.Photo.Description, Timezone: view.Library.Timezone, PolicyRevision: strconv.FormatInt(view.Library.Revision, 10), CatalogRevision: strconv.FormatInt(view.CatalogRevision, 10), Tags: []string{}, Fields: []MetadataFieldDTO{}}
	for _, field := range view.Fields {
		f := MetadataFieldDTO{Name: field.Name, Issue: field.Issue, HistoryMore: field.HistoryMore, History: []ProvenanceDTO{}, Conflicts: []ProvenanceDTO{}}
		for _, m := range field.History {
			f.History = append(f.History, provenanceDTO(m))
		}
		for _, m := range field.Selection.Conflicts {
			f.Conflicts = append(f.Conflicts, provenanceDTO(m))
		}
		if m := field.Selection.Value; m != nil {
			f.Value = string(m.Value)
			f.SourceKind = m.SourceKind
			f.SourceRef = m.SourceRef
			f.SourceRevision = m.SourceRevision
			f.Confidence = m.Confidence
			switch field.Name {
			case "capture_date":
				var input catalog.DateInput
				if err := json.Unmarshal(m.Value, &input); err != nil {
					f.Issue = "Stored capture date needs explicit override: " + err.Error()
				} else {
					out.Date = dateDTO(input)
				}
				out.DateIssue = field.Issue
			case "tags":
				if err := json.Unmarshal(m.Value, &out.Tags); err != nil {
					f.Issue = "Stored tags are not a string array; set an explicit override"
					out.Tags = []string{}
				} else if out.Tags == nil {
					f.Issue = "Stored tags are null; set an explicit override"
					out.Tags = []string{}
				} else if err := (catalog.MetadataEdit{Tags: &out.Tags}).Validate(view.Library.Timezone); err != nil {
					f.Issue = "Stored tags need review: " + err.Error()
				}
			case "rating":
				if err := json.Unmarshal(m.Value, &out.Rating); err != nil {
					f.Issue = "Stored rating is not an integer; set an explicit override"
					out.Rating = nil
				} else if out.Rating != nil && (*out.Rating < 0 || *out.Rating > 5) {
					f.Issue = "Stored rating is outside 0-5; set an explicit override"
				}
			case "location":
				if err := json.Unmarshal(m.Value, &out.Location); err != nil {
					f.Issue = "Stored location is invalid; set an explicit override"
					out.Location = nil
				} else if out.Location != nil {
					location := out.Location.catalogLocation()
					if err := (catalog.MetadataEdit{Location: &location}).Validate(view.Library.Timezone); err != nil {
						f.Issue = "Stored location needs review: " + err.Error()
						out.Location = nil
					}
				}
			}
		}
		if field.Name == "capture_date" {
			out.DateIssue = field.Issue
		}
		if field.Date != nil {
			out.AssumedUTC = field.Date.AssumedUTC
			if field.Date.UTC != nil {
				out.DateUTC = *field.Date.UTC
			}
		}
		out.Fields = append(out.Fields, f)
	}
	return out
}
func (l *listener) metadataRequest(w http.ResponseWriter, r *http.Request) {
	if l.host.store == nil {
		problem(w, 503, "Catalog unavailable")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "Metadata queries unsupported")
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/library/photos/"), "/")
	if len(parts) != 2 || parts[1] != "metadata" {
		problem(w, 404, "Metadata route not found")
		return
	}
	id, err := catalog.ParseID(parts[0])
	if err != nil {
		problem(w, 400, "Invalid photo ID")
		return
	}
	if r.Method == "POST" {
		var input MetadataCommand
		if !decode(w, r, &input) {
			return
		}
		revision, err := jobRevision(input.ExpectedRevision)
		if err != nil {
			problem(w, 400, "Invalid photo revision")
			return
		}
		policy, err := jobRevision(input.ExpectedPolicyRevision)
		if err != nil {
			problem(w, 400, "Invalid library policy revision")
			return
		}
		edit := catalog.MetadataEdit{ExpectedPolicyRevision: policy, Description: input.Description, Tags: input.Tags, Clear: input.Clear}
		if input.Date != nil {
			d := input.Date
			edit.Date = &catalog.DateInput{Original: d.Original, Local: d.Local, Precision: d.Precision, Zone: d.Zone, Ambiguity: d.Ambiguity}
			if d.OffsetMinutes != nil {
				if *d.OffsetMinutes < -840 || *d.OffsetMinutes > 840 {
					problem(w, 400, "Offset must be within 14 hours")
					return
				}
				v := int(*d.OffsetMinutes)
				edit.Date.OffsetMinutes = &v
			}
		}
		if input.Rating != nil {
			if *input.Rating < 0 || *input.Rating > 5 {
				problem(w, 400, "Rating must be 0-5")
				return
			}
			v := int(*input.Rating)
			edit.Rating = &v
		}
		if input.Location != nil {
			location := input.Location.catalogLocation()
			edit.Location = &location
		}
		if err := l.host.store.EditMetadata(r.Context(), id, revision, edit); err != nil {
			if errors.Is(err, catalog.ErrInvalidMetadata) {
				problem(w, 400, err.Error())
			} else {
				l.catalogProblem(w, err)
			}
			return
		}
		l.host.Invalidate()
	}
	view, err := l.host.store.PhotoMetadata(r.Context(), id)
	if err != nil {
		l.catalogProblem(w, err)
		return
	}
	out := metadataDTO(view)
	if loc := out.Location; loc != nil && loc.Latitude != nil && loc.Longitude != nil && strings.TrimSpace(loc.City) == "" {
		country, city, err := geography.Lookup(*loc.Latitude, *loc.Longitude)
		if err != nil {
			slog.Warn("offline photo location lookup failed", "error", err)
		} else if city != "" {
			out.ApproximateLocation = "Near " + city
			if country != "" {
				out.ApproximateLocation += ", " + country
			}
		} else {
			out.ApproximateLocation = country
		}
	}
	reply(w, 200, out)
}
