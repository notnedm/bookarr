// Package provision reconciles the rows declared through environment variables
// (docs/ARCHITECTURE.md §10.3) with the database at startup.
package provision

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/model"
	"github.com/notnedm/bookarr/internal/store"
)

// managedByEnv marks the rows this package owns.
const managedByEnv = "env"

// Apply makes the env-managed root folders and download clients match env. It is
// idempotent.
func Apply(ctx context.Context, st *store.Store, env *config.Env, logger *slog.Logger) error {
	if err := rootFolders(ctx, st, env.RootFolders, logger); err != nil {
		return err
	}
	return downloadClients(ctx, st, env.DownloadClients, logger)
}

func rootFolders(ctx context.Context, st *store.Store, want map[model.MediaType]string, logger *slog.Logger) error {
	rows, err := st.ListRootFolders(ctx)
	if err != nil {
		return err
	}
	// Hand back folders whose variable is gone or points elsewhere.
	for _, f := range rows {
		if f.ManagedBy == managedByEnv && want[f.MediaType] != f.Path {
			if err := st.SetRootFolderManagedBy(ctx, f.ID, ""); err != nil {
				return err
			}
			logger.Info("root folder is now user managed", "path", f.Path, "mediaType", f.MediaType)
		}
	}
	for _, mt := range model.MediaTypes {
		path := want[mt]
		if path == "" {
			continue
		}
		variable := "BOOKARR__ROOTFOLDERS__" + strings.ToUpper(string(mt))
		if err := os.MkdirAll(path, 0o755); err != nil {
			return fmt.Errorf("%s: %w", variable, err)
		}
		hasDefault := slices.ContainsFunc(rows, func(f store.RootFolder) bool { return f.MediaType == mt && f.IsDefault })
		i := slices.IndexFunc(rows, func(f store.RootFolder) bool { return f.Path == path })
		if i < 0 {
			f := store.RootFolder{Path: path, MediaType: mt, IsDefault: !hasDefault, ManagedBy: managedByEnv}
			if err := st.CreateRootFolder(ctx, &f); err != nil {
				return fmt.Errorf("%s: %w", variable, err)
			}
			logger.Info("added root folder", "path", path, "mediaType", mt)
			continue
		}
		f := rows[i]
		if f.MediaType != mt {
			return fmt.Errorf("%s: %s is already the root folder for %s", variable, path, f.MediaType)
		}
		if err := st.SetRootFolderManagedBy(ctx, f.ID, managedByEnv); err != nil {
			return err
		}
		if !hasDefault {
			if err := st.SetDefaultRootFolder(ctx, f.ID, mt); err != nil {
				return err
			}
		}
	}
	return nil
}

// downloadClients upserts one env-managed client per wanted EnvKey, keeping its
// row id and the user's enabled toggle, and deletes the env-managed rest.
func downloadClients(ctx context.Context, st *store.Store, want []store.DownloadClient, logger *slog.Logger) error {
	rows, err := st.ListDownloadClients(ctx)
	if err != nil {
		return err
	}
	rows = slices.DeleteFunc(rows, func(c store.DownloadClient) bool { return c.ManagedBy != managedByEnv })
	for _, c := range want {
		c.ManagedBy = managedByEnv
		i := slices.IndexFunc(rows, func(o store.DownloadClient) bool { return o.EnvKey == c.EnvKey })
		if i < 0 {
			if err := st.CreateDownloadClient(ctx, &c); err != nil {
				return err
			}
			logger.Info("added download client", "name", c.Name, "kind", c.Kind)
			continue
		}
		old := rows[i]
		rows = slices.Delete(rows, i, i+1)
		c.ID, c.Enabled, c.CreatedAt = old.ID, old.Enabled, old.CreatedAt
		if c != old {
			if err := st.UpdateDownloadClient(ctx, &c); err != nil {
				return err
			}
			logger.Info("updated download client", "name", c.Name, "kind", c.Kind)
		}
	}
	for _, c := range rows {
		if err := st.DeleteDownloadClient(ctx, c.ID); err != nil {
			return err
		}
		logger.Info("removed download client", "name", c.Name)
	}
	return nil
}
