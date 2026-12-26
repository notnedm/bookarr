package store

import "context"

const keyConversion = "conversion"

// Conversion is the "conversion" settings section.
type Conversion struct {
	Enabled          bool   `json:"enabled"`
	EbookConvertPath string `json:"ebookConvertPath"` // "" = auto-detect
	KindleFormat     string `json:"kindleFormat"`     // azw3|mobi
}

// Conversion returns the conversion settings.
func (s *Store) Conversion(ctx context.Context) (Conversion, error) {
	return section(ctx, s, keyConversion, Conversion{Enabled: true, KindleFormat: "azw3"})
}

// SetConversion stores the conversion settings.
func (s *Store) SetConversion(ctx context.Context, v Conversion) error {
	return s.setSection(ctx, keyConversion, v)
}
