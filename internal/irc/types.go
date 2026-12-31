// Package irc searches IRC book channels and receives files over DCC (§23).
// One Manager owns every IRC connection; it also implements the built-in
// "irc" download client, whose state lives on disk so downloads survive a
// restart.
package irc

import (
	"context"

	"github.com/notnedm/bookarr/internal/model"
)

// Source is one IRC indexer: a channel on a network and how to search it.
type Source struct {
	IndexerID int64
	Name      string // indexer name, copied into Release.Indexer
	model.IRCSource
}

// ClientConfig describes one "irc" download client row.
type ClientConfig struct {
	ID          int64
	Name        string
	DownloadDir string // absolute path on Bookarr's own filesystem
	// Source resolves the IRC indexer a download was requested from. Downloads
	// interrupted by a restart are requested again through it.
	Source func(ctx context.Context, indexerID int64) (Source, error)
}
