package store

import (
	"context"
	"database/sql"

	"github.com/notnedm/bookarr/internal/model"
)

// QualityProfile is a row of quality_profiles.
type QualityProfile struct {
	ID             int64
	Name           string
	MediaType      model.MediaType
	Formats        []string // best first
	CutoffFormat   string
	MinBitrateKbps int
	Languages      []string // empty = general.languages
	MinSizeMB      int64
	MaxSizeMB      int64
	RejectAbridged bool
	UpgradeAllowed bool
	IsDefault      bool
}

const profileCols = `id, name, media_type, formats, cutoff_format, min_bitrate_kbps, languages, min_size_mb, max_size_mb,
	reject_abridged, upgrade_allowed, is_default`

func scanProfile(r scanner, p *QualityProfile) error {
	return r.Scan(&p.ID, &p.Name, &p.MediaType, jsonCol{&p.Formats}, &p.CutoffFormat, &p.MinBitrateKbps,
		jsonCol{&p.Languages}, &p.MinSizeMB, &p.MaxSizeMB, &p.RejectAbridged, &p.UpgradeAllowed, &p.IsDefault)
}

// ListQualityProfiles returns every profile.
func (s *Store) ListQualityProfiles(ctx context.Context) ([]QualityProfile, error) {
	return queryAll(ctx, s.DB, scanProfile, `SELECT `+profileCols+` FROM quality_profiles ORDER BY media_type DESC, id`)
}

// GetQualityProfile returns the profile with id.
func (s *Store) GetQualityProfile(ctx context.Context, id int64) (*QualityProfile, error) {
	return queryOne(ctx, s.DB, scanProfile, `SELECT `+profileCols+` FROM quality_profiles WHERE id = ?`, id)
}

// DefaultQualityProfile returns the default profile of a media type, falling
// back to the oldest one.
func (s *Store) DefaultQualityProfile(ctx context.Context, mt model.MediaType) (*QualityProfile, error) {
	return queryOne(ctx, s.DB, scanProfile,
		`SELECT `+profileCols+` FROM quality_profiles WHERE media_type = ? ORDER BY is_default DESC, id LIMIT 1`, mt)
}

// CreateQualityProfile inserts p and sets its ID. A default profile replaces
// the previous default of its media type.
func (s *Store) CreateQualityProfile(ctx context.Context, p *QualityProfile) error {
	return s.saveProfile(ctx, p, func(tx *sql.Tx, formats, languages string) (err error) {
		p.ID, err = insert(ctx, tx, `INSERT INTO quality_profiles(name, media_type, formats, cutoff_format, min_bitrate_kbps,
				languages, min_size_mb, max_size_mb, reject_abridged, upgrade_allowed, is_default)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			p.Name, p.MediaType, formats, p.CutoffFormat, p.MinBitrateKbps, languages, p.MinSizeMB, p.MaxSizeMB,
			p.RejectAbridged, p.UpgradeAllowed, p.IsDefault)
		return err
	})
}

// UpdateQualityProfile writes every column of p. A default profile replaces
// the previous default of its media type.
func (s *Store) UpdateQualityProfile(ctx context.Context, p *QualityProfile) error {
	return s.saveProfile(ctx, p, func(tx *sql.Tx, formats, languages string) error {
		return exec1(ctx, tx, `UPDATE quality_profiles SET name=?, media_type=?, formats=?, cutoff_format=?, min_bitrate_kbps=?,
				languages=?, min_size_mb=?, max_size_mb=?, reject_abridged=?, upgrade_allowed=?, is_default=? WHERE id=?`,
			p.Name, p.MediaType, formats, p.CutoffFormat, p.MinBitrateKbps, languages, p.MinSizeMB, p.MaxSizeMB,
			p.RejectAbridged, p.UpgradeAllowed, p.IsDefault, p.ID)
	})
}

func (s *Store) saveProfile(ctx context.Context, p *QualityProfile, save func(tx *sql.Tx, formats, languages string) error) error {
	formats, err := jsonList(p.Formats)
	if err != nil {
		return err
	}
	languages, err := jsonList(p.Languages)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if err := save(tx, formats, languages); err != nil {
			return err
		}
		if !p.IsDefault {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE quality_profiles SET is_default = 0 WHERE media_type = ? AND id != ?`, p.MediaType, p.ID)
		return err
	})
}

// DeleteQualityProfile removes a profile; media using it lose the reference.
func (s *Store) DeleteQualityProfile(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM quality_profiles WHERE id = ?`, id)
}
