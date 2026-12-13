package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/otuschhoff/piclib/internal/geometry"
	"github.com/otuschhoff/piclib/internal/source"
)

type AIConfig struct {
	Enabled, Recognition bool
	Model                string
	Revision             int64
}

type AIAnalysis struct {
	File                                     ID
	SourceRevision, Model, Basis, Provenance string
	ConfigRevision                           int64
	Root                                     ID
	RootRevision                             int64
	Signature                                source.Signature
	Detections                               []AIDetection
}

type AIDetection struct {
	ID         string
	Region     geometry.Rect
	Confidence float64
	// Embedding must be opaque authenticated ciphertext, encrypted by the caller.
	// The catalog cannot validate encryption and never interprets the blob.
	Embedding []byte `json:"-"`
}

type AIFace struct {
	ID, Person, State, Model, SourceRevision string
	File, Representation                     ID
	Revision                                 int64
	Confidence                               float64
	Embedding                                []byte `json:"-"`
}

type AIStats struct{ Analyses, Faces, Embeddings int64 }

func readAIConfig(row scanner) (c AIConfig, err error) {
	err = row.Scan(&c.Enabled, &c.Recognition, &c.Model, &c.Revision)
	return
}

const aiConfigQuery = "SELECT enabled,recognition,model,revision FROM ai_config WHERE singleton=1"

func (s *Store) AIConfiguration(ctx context.Context) (c AIConfig, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		var err error
		c, err = readAIConfig(db.QueryRowContext(ctx, aiConfigQuery))
		return err
	})
	return
}

func validAIModel(model string) bool { return text(model, 256) && strings.TrimSpace(model) != "" }

func cancelAIJobs(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET state='cancel_requested',revision=revision+1,updated_ns=?
		WHERE kind='face-analysis-v1' AND state IN ('queued','running','interrupted')`, time.Now().UnixNano()); err != nil {
		return err
	}
	// Invalidate outstanding leases immediately; a late worker cannot settle its old item.
	if _, err := tx.ExecContext(ctx, `UPDATE job_items SET state='cancelled',lease='',error_code='cancelled'
		WHERE state IN ('pending','running') AND job_id IN
		(SELECT id FROM jobs WHERE kind='face-analysis-v1' AND state='cancel_requested')`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM jobs WHERE kind='face-analysis-v1' AND state='cancel_requested'")
	if err != nil {
		return err
	}
	var ids []ID
	for rows.Next() {
		var id ID
		if err := rows.Scan(&id); err != nil {
			return errors.Join(err, rows.Close())
		}
		ids = append(ids, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, id := range ids {
		if err := settle(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ConfigureAI(ctx context.Context, expected int64, enabled, recognition bool, model string) (c AIConfig, err error) {
	if recognition && !enabled || enabled && !validAIModel(model) || model != "" && !validAIModel(model) {
		return c, fmt.Errorf("%w: invalid AI configuration", ErrInvariant)
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		c, err = readAIConfig(tx.QueryRowContext(ctx, aiConfigQuery))
		if err != nil {
			return err
		}
		if c.Revision != expected {
			return ErrConflict
		}
		if c.Enabled == enabled && c.Recognition == recognition && c.Model == model {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "UPDATE ai_config SET enabled=?,recognition=?,model=?,revision=revision+1 WHERE singleton=1", enabled, recognition, model); err != nil {
			return err
		}
		c = AIConfig{Enabled: enabled, Recognition: recognition, Model: model, Revision: c.Revision + 1}
		return cancelAIJobs(ctx, tx)
	})
	return
}

// CommitAIAnalysis accepts caller-computed SourceRevision (a canonical SHA-256 token).
// Signature is mandatory independent evidence, checked against the current observation.
// Neither source paths nor image bytes belong in Provenance; it is transform metadata.
// An exact analysis-key retry is a no-op, preserving all subsequent manual decisions.
// Callers must derive stable detection UUIDs from model, file, source revision,
// basis and region. Across settings epochs, matching immutable detection IDs
// reuse native faces without changing any manual annotations.
func (s *Store) CommitAIAnalysis(ctx context.Context, a AIAnalysis) error {
	if _, err := a.File.Int64(); err != nil {
		return fmt.Errorf("%w: invalid AI file", ErrInvariant)
	}
	if _, err := a.Root.Int64(); err != nil {
		return fmt.Errorf("%w: invalid AI root", ErrInvariant)
	}
	if !canonicalHash(a.SourceRevision) || !validAIModel(a.Model) || a.ConfigRevision < 1 || a.RootRevision < 1 ||
		(a.Basis != "upright_full" && a.Basis != "representation_preview") ||
		len(a.Provenance) > 65536 || !json.Valid([]byte(a.Provenance)) || len(a.Detections) > 100 {
		return fmt.Errorf("%w: invalid AI analysis", ErrInvariant)
	}
	seen := make(map[string]bool)
	for _, d := range a.Detections {
		id, err := uuid.Parse(d.ID)
		if err != nil || id.String() != d.ID || id == uuid.Nil || seen[d.ID] ||
			math.IsNaN(d.Confidence) || math.IsInf(d.Confidence, 0) || d.Confidence < 0 || d.Confidence > 1 || len(d.Embedding) > 4096 {
			return fmt.Errorf("%w: invalid AI detection", ErrInvariant)
		}
		if err := d.Region.Validate(); err != nil {
			return fmt.Errorf("%w: invalid AI region", ErrInvariant)
		}
		seen[d.ID] = true
	}
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFileAccess(ctx, tx, a.File); err != nil {
			return err
		}
		c, err := readAIConfig(tx.QueryRowContext(ctx, aiConfigQuery))
		if err != nil {
			return err
		}
		if !c.Enabled || c.Revision != a.ConfigRevision || c.Model != a.Model {
			return ErrConflict
		}
		for _, d := range a.Detections {
			if !c.Recognition && len(d.Embedding) != 0 {
				return fmt.Errorf("%w: recognition disabled", ErrConflict)
			}
		}
		var rep ID
		var signature, hash, pipeline string
		err = tx.QueryRowContext(ctx, `SELECT f.representation_id,o.signature,o.sha256,o.pipeline FROM file_instances f
			JOIN representations r ON r.id=f.representation_id JOIN photo_versions v ON v.id=r.version_id
			JOIN photos p ON p.id=v.photo_id JOIN file_observations o ON o.file_id=f.id
			JOIN authorized_roots g ON g.root_id=f.root_id
			WHERE f.id=? AND f.root_id=? AND f.status='present' AND p.deleted=0 AND g.active=1 AND g.revision=?`,
			a.File, a.Root, a.RootRevision).Scan(&rep, &signature, &hash, &pipeline)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		var observed source.Signature
		if err := json.Unmarshal([]byte(signature), &observed); err != nil {
			return err
		}
		if !source.Matches(observed, a.Signature) || !source.Matches(a.Signature, observed) {
			return ErrConflict
		}
		current, err := scanObserved(tx.QueryRowContext(ctx, "SELECT "+observedColumns+observedJoin+" WHERE f.id=?", a.File))
		if err != nil {
			return err
		}
		if current.Orientation != 0 && ThumbnailSourceRevision(current) != a.SourceRevision {
			return ErrConflict
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO ai_analyses(file_id,representation_id,source_revision,model,config_revision,root_id,root_revision,signature,source_hash,pipeline)
			VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(file_id,source_revision,model,config_revision) DO NOTHING`,
			a.File, rep, a.SourceRevision, a.Model, a.ConfigRevision, a.Root, a.RootRevision, signature, hash, pipeline)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			var oldSignature, oldHash, oldPipeline string
			var oldRep, oldRoot ID
			var oldRootRevision int64
			if err := tx.QueryRowContext(ctx, `SELECT signature,source_hash,pipeline,representation_id,root_id,root_revision
				FROM ai_analyses WHERE file_id=? AND source_revision=? AND model=? AND config_revision=?`,
				a.File, a.SourceRevision, a.Model, a.ConfigRevision).Scan(&oldSignature, &oldHash, &oldPipeline, &oldRep, &oldRoot, &oldRootRevision); err != nil {
				return err
			}
			var old source.Signature
			if err := json.Unmarshal([]byte(oldSignature), &old); err != nil {
				return err
			}
			if !source.Matches(old, observed) || !source.Matches(observed, old) || oldHash != hash || oldPipeline != pipeline ||
				oldRep != rep || oldRoot != a.Root || oldRootRevision != a.RootRevision {
				return ErrConflict
			}
			return nil
		}
		analysis, err := result.LastInsertId()
		if err != nil {
			return err
		}
		for _, d := range a.Detections {
			if err := commitAIDetection(ctx, tx, a, rep, analysis, d); err != nil {
				return err
			}
		}
		return nil
	})
}

func commitAIDetection(ctx context.Context, tx *sql.Tx, a AIAnalysis, rep ID, analysis int64, d AIDetection) error {
	var embedding any
	if len(d.Embedding) > 0 {
		embedding = d.Embedding
	}
	f, err := scanFace(tx.QueryRowContext(ctx, "SELECT "+faceColumns+" FROM faces f WHERE f.id=?", d.ID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var file, originalRep ID
		var model, revision, basis string
		var original geometry.Rect
		err := tx.QueryRowContext(ctx, `SELECT a.file_id,a.representation_id,a.model,a.source_revision,
			af.detection_x,af.detection_y,af.detection_w,af.detection_h,af.detection_basis
			FROM ai_faces af JOIN ai_analyses a ON a.id=af.analysis_id WHERE af.face_id=?`, d.ID).
			Scan(&file, &originalRep, &model, &revision, &original.X, &original.Y, &original.W, &original.H, &basis)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if file != a.File || originalRep != rep || model != a.Model || revision != a.SourceRevision || original != d.Region || basis != a.Basis {
			return ErrConflict
		}
		eligible := !f.Deleted && (f.State == "unknown" || f.State == "confirmed") &&
			f.Region == original && f.Basis == basis && f.File == file && f.Representation == originalRep && f.SourceRevision == revision
		if eligible && f.Person != "" {
			p, err := readPerson(ctx, tx, f.Person)
			if err != nil {
				return err
			}
			eligible = !p.Deleted
		}
		if !eligible {
			embedding = nil
		}
		// Move only the AI record to the latest completed epoch. Never update faces:
		// person/state, geometry, provenance and native revision are manual-owned.
		_, err = tx.ExecContext(ctx, "UPDATE ai_faces SET analysis_id=?,confidence=?,embedding=? WHERE face_id=?", analysis, d.Confidence, embedding, d.ID)
		return err
	}
	provenance, err := json.Marshal(struct {
		Model      string          `json:"model"`
		Confidence float64         `json:"confidence"`
		Transform  json.RawMessage `json:"transform"`
	}{a.Model, d.Confidence, json.RawMessage(a.Provenance)})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO faces(id,representation_id,file_id,source_revision,state,x,y,w,h,basis,provenance)
				VALUES(?,?,?,?,'unknown',?,?,?,?,?,?)`, d.ID, rep, a.File, a.SourceRevision, d.Region.X, d.Region.Y, d.Region.W, d.Region.H, a.Basis, string(provenance)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ai_faces(face_id,analysis_id,confidence,embedding,detection_x,detection_y,detection_w,detection_h,detection_basis)
		VALUES(?,?,?,?,?,?,?,?,?)`, d.ID, analysis, d.Confidence, embedding, d.Region.X, d.Region.Y, d.Region.W, d.Region.H, a.Basis)
	return err
}

// aiLive joins both ownership chains so manual changes cannot transplant a vector.
// json_tree compares scalar signature fields independent of JSON member ordering.
const aiLive = ` FROM ai_faces af JOIN ai_analyses a ON a.id=af.analysis_id
	JOIN faces f ON f.id=af.face_id JOIN file_instances fi ON fi.id=a.file_id
	JOIN representations r ON r.id=fi.representation_id JOIN photo_versions v ON v.id=r.version_id
	JOIN photos p ON p.id=v.photo_id JOIN authorized_roots g ON g.root_id=fi.root_id
	JOIN file_observations o ON o.file_id=fi.id LEFT JOIN people pe ON pe.id=f.person_id
	WHERE f.deleted=0 AND f.state IN ('unknown','confirmed') AND (pe.id IS NULL OR pe.deleted=0)
	AND fi.status='present' AND p.deleted=0 AND g.active=1 AND g.root_id=a.root_id AND g.revision=a.root_revision
	AND f.file_id=a.file_id AND f.representation_id=a.representation_id AND r.id=a.representation_id
	AND f.source_revision=a.source_revision
	AND coalesce(json_extract(f.provenance,'$.transform.catalogOrientation'),0)=CAST(` + orientationExpression + ` AS INTEGER)
	AND o.sha256=a.source_hash AND o.pipeline=a.pipeline
	AND NOT EXISTS(SELECT fullkey,type,atom FROM json_tree(a.signature) WHERE atom IS NOT NULL
		EXCEPT SELECT fullkey,type,atom FROM json_tree(o.signature) WHERE atom IS NOT NULL)
	AND NOT EXISTS(SELECT fullkey,type,atom FROM json_tree(o.signature) WHERE atom IS NOT NULL
		EXCEPT SELECT fullkey,type,atom FROM json_tree(a.signature) WHERE atom IS NOT NULL)`

// AIFaces returns the first page for state "" (all eligible), "unknown", or "confirmed".
// For compatibility with the original cursor-only API, a canonical UUID in selector
// instead advances an unfiltered page. Prefer AIFacesPage for explicit state/cursor use.
func (s *Store) AIFaces(ctx context.Context, model, selector string, limit int) ([]AIFace, bool, error) {
	if selector == "" || selector == "unknown" || selector == "confirmed" {
		return s.AIFacesPage(ctx, model, selector, "", limit)
	}
	return s.AIFacesPage(ctx, model, "", selector, limit)
}

// AIFacesPage is an internal matching interface, not a UI response: Embedding is ciphertext.
// Model is mandatory and exact; state is "", "unknown", or "confirmed".
// Cursor IDs use ascending canonical UUID order. Pass the last returned ID as after.
func (s *Store) AIFacesPage(ctx context.Context, model, state, after string, limit int) (out []AIFace, more bool, err error) {
	if !validAIModel(model) || limit < 1 || limit > 200 || state != "" && state != "unknown" && state != "confirmed" {
		return nil, false, fmt.Errorf("%w: invalid AI page", ErrInvariant)
	}
	if after != "" {
		id, err := uuid.Parse(after)
		if err != nil || id.String() != after {
			return nil, false, fmt.Errorf("%w: invalid AI cursor", ErrInvariant)
		}
	}
	out = []AIFace{}
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		rows, err := db.QueryContext(ctx, `SELECT f.id,coalesce(f.person_id,''),f.state,a.model,a.source_revision,
			f.file_id,f.representation_id,f.revision,af.confidence,af.embedding`+aiLive+
			` AND (p.private=0 OR ?) AND a.model=? AND (?='' OR f.state=?) AND f.id>? ORDER BY f.id LIMIT ?`, privateAccess(ctx), model, state, state, after, limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f AIFace
			if err := rows.Scan(&f.ID, &f.Person, &f.State, &f.Model, &f.SourceRevision, &f.File, &f.Representation, &f.Revision, &f.Confidence, &f.Embedding); err != nil {
				return err
			}
			out = append(out, f)
		}
		more = len(out) > limit
		if more {
			out = out[:limit]
		}
		return rows.Err()
	})
	return
}

// AIStats counts all durable AI rows, including inactive annotations awaiting purge.
func (s *Store) AIStats(ctx context.Context) (stats AIStats, err error) {
	err = s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		return db.QueryRowContext(ctx, `WITH visible AS (SELECT a.id FROM ai_analyses a JOIN representations r ON r.id=a.representation_id JOIN photo_versions v ON v.id=r.version_id JOIN photos p ON p.id=v.photo_id WHERE p.private=0 OR ?)
SELECT (SELECT count(*) FROM visible),
			(SELECT count(*) FROM ai_faces WHERE analysis_id IN (SELECT id FROM visible)),(SELECT count(*) FROM ai_faces WHERE embedding IS NOT NULL AND analysis_id IN (SELECT id FROM visible))`, privateAccess(ctx)).
			Scan(&stats.Analyses, &stats.Faces, &stats.Embeddings)
	})
	return
}

// PurgeAIInactive physically removes opaque blobs no longer eligible for matching.
// Detection metadata remains available to native review; erased vectors never resurrect on undo.
func (s *Store) PurgeAIInactive(ctx context.Context) error {
	return s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE ai_faces SET embedding=NULL WHERE embedding IS NOT NULL AND face_id NOT IN (SELECT af.face_id`+aiLive+`)`)
		return err
	})
}

// EraseAI physically deletes annotations/history, or NULLs every encrypted blob.
// SQLite WAL/free pages and existing backups can retain prior ciphertext/annotations;
// this is logical catalog erasure, not a claim of secure media or backup destruction.
func (s *Store) EraseAI(ctx context.Context, expected int64, scope string) (c AIConfig, err error) {
	if scope != "embeddings" && scope != "annotations" {
		return c, fmt.Errorf("%w: invalid AI erase scope", ErrInvariant)
	}
	err = s.write(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		c, err = readAIConfig(tx.QueryRowContext(ctx, aiConfigQuery))
		if err != nil {
			return err
		}
		if c.Revision != expected {
			return ErrConflict
		}
		if scope == "annotations" {
			for _, table := range []string{"ai_faces", "ai_analyses", "people_history", "faces", "people"} {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, "UPDATE catalog_clock SET revision=revision+1"); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, "UPDATE ai_faces SET embedding=NULL"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE ai_config SET enabled=0,recognition=0,revision=revision+1 WHERE singleton=1"); err != nil {
			return err
		}
		c.Enabled, c.Recognition, c.Revision = false, false, c.Revision+1
		return cancelAIJobs(ctx, tx)
	})
	return
}
