package faceai

import (
	"context"
	"errors"
	"github.com/otuschhoff/piclib/internal/catalog"
	"github.com/otuschhoff/piclib/internal/storage"
)

// WithBackupState freezes settings/erasure and key publication while a private
// catalog snapshot and its explicitly consented key companion are captured.
func (s *Service) WithBackupState(ctx context.Context, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

// ValidateBackupBiometrics authenticates every retained ciphertext, including
// inactive faces, without exposing vectors or reading any external source root.
func ValidateBackupBiometrics(ctx context.Context, database string, key []byte) (result error) {
	db, err := storage.Open(database)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, db.Close()) }()
	rows, err := db.QueryContext(ctx, `SELECT af.face_id,a.model,a.source_revision,af.embedding FROM ai_faces af JOIN ai_analyses a ON a.id=af.analysis_id WHERE af.embedding IS NOT NULL ORDER BY af.face_id`)
	if err != nil {
		return err
	}
	defer func() { result = errors.Join(result, rows.Close()) }()
	for rows.Next() {
		var face catalog.AIFace
		if err := rows.Scan(&face.ID, &face.Model, &face.SourceRevision, &face.Embedding); err != nil {
			return err
		}
		vector, err := decodeVector(key, face)
		clear(vector)
		if err != nil {
			return err
		}
	}
	return rows.Err()
}
