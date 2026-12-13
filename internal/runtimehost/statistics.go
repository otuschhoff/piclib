package runtimehost

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type StatsMetricsDTO struct {
	Photos          string `json:"photos"`
	Files           string `json:"files"`
	Bytes           string `json:"bytes"`
	UnknownSizes    string `json:"unknownSizes"`
	Missing         string `json:"missing"`
	Offline         string `json:"offline"`
	UniqueBytes     string `json:"uniqueBytes"`
	DuplicateGroups string `json:"duplicateGroups"`
	RedundantBytes  string `json:"redundantBytes"`
}
type StatisticsCategoryDTO struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	StatsMetricsDTO
}
type StatisticsYearDTO struct {
	Year       string                  `json:"year"`
	Categories []StatisticsCategoryDTO `json:"categories"`
}
type StatisticsAuxiliaryDTO struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	State     string `json:"state"`
	UpdatedAt string `json:"updatedAt"`
	Note      string `json:"note"`
	Files     string `json:"files"`
	Bytes     string `json:"bytes"`
}
type StatisticsDriveDTO struct {
	Configured         bool   `json:"configured"`
	Connected          bool   `json:"connected"`
	EnabledSelections  string `json:"enabledSelections"`
	DisabledSelections string `json:"disabledSelections"`
	LastVerifiedAt     string `json:"lastVerifiedAt"`
}
type StatisticsDTO struct {
	Ready               bool                     `json:"ready"`
	Stale               bool                     `json:"stale"`
	Generation          string                   `json:"generation"`
	CatalogRevision     string                   `json:"catalogRevision"`
	CurrentRevision     string                   `json:"currentRevision"`
	SyncRevision        string                   `json:"syncRevision"`
	CurrentSyncRevision string                   `json:"currentSyncRevision"`
	UpdatedAt           string                   `json:"updatedAt"`
	Rebuilding          bool                     `json:"rebuilding"`
	JobID               string                   `json:"jobId"`
	Error               string                   `json:"error"`
	Notes               []string                 `json:"notes"`
	Categories          []StatisticsCategoryDTO  `json:"categories"`
	Years               []StatisticsYearDTO      `json:"years"`
	Auxiliary           []StatisticsAuxiliaryDTO `json:"auxiliary"`
	Drive               StatisticsDriveDTO       `json:"drive"`
}
type StatisticsRecordDTO struct {
	PhotoID         string `json:"photoId"`
	FileID          string `json:"fileId"`
	Title           string `json:"title"`
	Year            string `json:"year"`
	Kind            string `json:"kind"`
	Status          string `json:"status"`
	Bytes           string `json:"bytes"`
	UnknownSize     bool   `json:"unknownSize"`
	Hash            string `json:"hash"`
	Redundant       bool   `json:"redundant"`
	Reason          string `json:"reason"`
	UniqueBytes     string `json:"uniqueBytes"`
	DuplicateGroups string `json:"duplicateGroups"`
	RedundantBytes  string `json:"redundantBytes"`
}
type StatisticsRecordsDTO struct {
	Generation string                `json:"generation"`
	Records    []StatisticsRecordDTO `json:"records"`
	NextCursor string                `json:"nextCursor"`
}
type StatisticsRebuildCommand struct {
	Confirmed bool `json:"confirmed"`
}
type StatisticsRebuildDTO struct {
	JobID string `json:"jobId"`
}

func statisticsMetricsDTO(m catalog.StatisticsMetrics) StatsMetricsDTO {
	return StatsMetricsDTO{
		Photos: decimal(m.Photos), Files: decimal(m.Files), Bytes: decimal(m.Bytes),
		UnknownSizes: decimal(m.UnknownSizes), Missing: decimal(m.Missing), Offline: decimal(m.Offline),
		UniqueBytes: decimal(m.UniqueBytes), DuplicateGroups: decimal(m.DuplicateGroups), RedundantBytes: decimal(m.RedundantBytes),
	}
}
func decimal(n int64) string { return strconv.FormatInt(n, 10) }
func statisticsDTO(s catalog.StatisticsSnapshot) StatisticsDTO {
	out := StatisticsDTO{
		Ready: s.Ready, Stale: s.Stale, Generation: decimal(s.Generation), CatalogRevision: decimal(s.CatalogRevision),
		CurrentRevision: decimal(s.CurrentRevision), SyncRevision: decimal(s.SyncRevision), CurrentSyncRevision: decimal(s.CurrentSyncRevision),
		UpdatedAt: s.UpdatedAt, Rebuilding: s.Rebuilding, JobID: s.JobID, Error: s.Error,
		Notes: []string{}, Categories: []StatisticsCategoryDTO{}, Years: []StatisticsYearDTO{}, Auxiliary: []StatisticsAuxiliaryDTO{},
		Drive: StatisticsDriveDTO{s.Drive.Configured, s.Drive.Connected, decimal(s.Drive.EnabledSelections), decimal(s.Drive.DisabledSelections), s.Drive.LastVerifiedAt},
	}
	out.Notes = append(out.Notes, s.Notes...)
	for _, c := range s.Categories {
		out.Categories = append(out.Categories, StatisticsCategoryDTO{c.ID, c.Label, statisticsMetricsDTO(c.StatisticsMetrics)})
	}
	for _, y := range s.Years {
		year := StatisticsYearDTO{Year: y.Year, Categories: []StatisticsCategoryDTO{}}
		for _, c := range y.Categories {
			year.Categories = append(year.Categories, StatisticsCategoryDTO{c.ID, c.Label, statisticsMetricsDTO(c.StatisticsMetrics)})
		}
		out.Years = append(out.Years, year)
	}
	for _, a := range s.Auxiliary {
		out.Auxiliary = append(out.Auxiliary, StatisticsAuxiliaryDTO{a.ID, a.Label, a.State, a.UpdatedAt, a.Note, decimal(a.Files), decimal(a.Bytes)})
	}
	return out
}
func statisticsRecordsDTO(p catalog.StatisticsRecordsPage) StatisticsRecordsDTO {
	out := StatisticsRecordsDTO{Generation: decimal(p.Generation), Records: []StatisticsRecordDTO{}, NextCursor: p.NextCursor}
	for _, f := range p.Records {
		out.Records = append(out.Records, StatisticsRecordDTO{
			PhotoID: string(f.PhotoID), FileID: string(f.FileID), Title: f.Title, Year: f.Year, Kind: f.Kind, Status: f.Status,
			Bytes: decimal(f.Bytes), UnknownSize: f.UnknownSize, Hash: f.Hash, Redundant: f.Redundant, Reason: f.Reason,
			UniqueBytes: decimal(f.UniqueBytes), DuplicateGroups: decimal(f.DuplicateGroups), RedundantBytes: decimal(f.RedundantBytes),
		})
	}
	return out
}
func (l *listener) statisticsOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.RawQuery != "" {
		problem(w, 400, "GET without query required")
		return
	}
	if l.host.statistics == nil {
		problem(w, 503, "Statistics unavailable")
		return
	}
	out, err := l.host.statistics.Snapshot(r.Context())
	if err != nil {
		l.catalogProblem(w, err)
		return
	}
	reply(w, 200, statisticsDTO(out))
}
func (l *listener) statisticsRecords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		problem(w, 405, "GET required")
		return
	}
	if l.host.statistics == nil {
		problem(w, 503, "Statistics unavailable")
		return
	}
	query := r.URL.Query()
	for key, values := range query {
		if len(values) != 1 || key != "category" && key != "year" && key != "generation" && key != "cursor" && key != "limit" {
			problem(w, 400, "Invalid statistics query")
			return
		}
	}
	generation, err := strconv.ParseInt(query.Get("generation"), 10, 64)
	if err != nil || generation < 1 || decimal(generation) != query.Get("generation") {
		problem(w, 400, "Snapshot generation required")
		return
	}
	limit := 100
	if query.Get("limit") != "" {
		limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil {
			problem(w, 400, "Invalid page limit")
			return
		}
	}
	out, err := l.host.statistics.Records(r.Context(), catalog.StatisticsRecordsQuery{
		Category: query.Get("category"), Year: query.Get("year"), Generation: generation, Cursor: query.Get("cursor"), Limit: limit,
	})
	if err != nil {
		if errors.Is(err, catalog.ErrInvariant) {
			problem(w, 400, "Invalid statistics category, year, cursor or page limit")
			return
		}
		l.catalogProblem(w, err)
		return
	}
	reply(w, 200, statisticsRecordsDTO(out))
}
func (l *listener) rebuildStatistics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		problem(w, 405, "POST without query required")
		return
	}
	if l.host.statistics == nil {
		problem(w, 503, "Statistics unavailable")
		return
	}
	var in StatisticsRebuildCommand
	if !decode(w, r, &in) {
		return
	}
	if !in.Confirmed {
		problem(w, 400, "Explicit rebuild confirmation required")
		return
	}
	id, err := l.host.statistics.Rebuild(r.Context())
	if err != nil {
		l.catalogProblem(w, err)
		return
	}
	reply(w, 202, StatisticsRebuildDTO{JobID: id})
}
