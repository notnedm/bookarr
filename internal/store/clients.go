package store

import (
	"context"
	"time"
)

// DownloadClient is a row of download_clients.
type DownloadClient struct {
	ID             int64
	Name           string
	Kind           string // transmission|qbittorrent
	Host           string
	Port           int
	UseTLS         bool
	URLBase        string
	Username       string
	Password       string
	APIKey         string // SABnzbd
	Label          string // "" is stored as bookarr
	DownloadDir    string
	RemotePath     string
	LocalPath      string
	Enabled        bool
	Priority       int
	RemoveOnImport bool
	ManagedBy      string // "" (user) | "env"
	EnvKey         string // <ID> of BOOKARR__DOWNLOADCLIENTS__<ID>__* when ManagedBy == "env"
	CreatedAt      time.Time
}

const clientCols = `id, name, kind, host, port, use_tls, url_base, username, password, label, download_dir,
	remote_path, local_path, enabled, priority, remove_on_import, managed_by, api_key, env_key, created_at`

func scanClient(r scanner, c *DownloadClient) error {
	return r.Scan(&c.ID, &c.Name, &c.Kind, &c.Host, &c.Port, &c.UseTLS, &c.URLBase, &c.Username, &c.Password, &c.Label,
		&c.DownloadDir, &c.RemotePath, &c.LocalPath, &c.Enabled, &c.Priority, &c.RemoveOnImport, &c.ManagedBy, &c.APIKey, &c.EnvKey,
		timeCol{&c.CreatedAt})
}

// CreateDownloadClient inserts c and sets its ID.
func (s *Store) CreateDownloadClient(ctx context.Context, c *DownloadClient) error {
	if c.Label == "" {
		c.Label = "bookarr"
	}
	stamp(&c.CreatedAt)
	id, err := insert(ctx, s.DB, `INSERT INTO download_clients(name, kind, host, port, use_tls, url_base, username, password,
			label, download_dir, remote_path, local_path, enabled, priority, remove_on_import, managed_by, api_key, env_key,
			created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.Name, c.Kind, c.Host, c.Port, c.UseTLS, c.URLBase, c.Username, c.Password, c.Label, c.DownloadDir,
		c.RemotePath, c.LocalPath, c.Enabled, c.Priority, c.RemoveOnImport, c.ManagedBy, c.APIKey, c.EnvKey,
		formatTime(c.CreatedAt))
	c.ID = id
	return err
}

// GetDownloadClient returns the client with id.
func (s *Store) GetDownloadClient(ctx context.Context, id int64) (*DownloadClient, error) {
	return queryOne(ctx, s.DB, scanClient, `SELECT `+clientCols+` FROM download_clients WHERE id = ?`, id)
}

// ListDownloadClients returns every client in priority order.
func (s *Store) ListDownloadClients(ctx context.Context) ([]DownloadClient, error) {
	return queryAll(ctx, s.DB, scanClient, `SELECT `+clientCols+` FROM download_clients ORDER BY priority, id`)
}

// UpdateDownloadClient writes every mutable column of c.
func (s *Store) UpdateDownloadClient(ctx context.Context, c *DownloadClient) error {
	if c.Label == "" {
		c.Label = "bookarr"
	}
	return exec1(ctx, s.DB, `UPDATE download_clients SET name=?, kind=?, host=?, port=?, use_tls=?, url_base=?, username=?,
			password=?, label=?, download_dir=?, remote_path=?, local_path=?, enabled=?, priority=?, remove_on_import=?,
			managed_by=?, api_key=?, env_key=? WHERE id=?`,
		c.Name, c.Kind, c.Host, c.Port, c.UseTLS, c.URLBase, c.Username, c.Password, c.Label, c.DownloadDir,
		c.RemotePath, c.LocalPath, c.Enabled, c.Priority, c.RemoveOnImport, c.ManagedBy, c.APIKey, c.EnvKey, c.ID)
}

// DeleteDownloadClient removes a client.
func (s *Store) DeleteDownloadClient(ctx context.Context, id int64) error {
	return exec1(ctx, s.DB, `DELETE FROM download_clients WHERE id = ?`, id)
}
