package store

import (
	"context"
	"testing"
	"time"
)

func TestMetadataCacheTTL(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	c := MetadataCache{St: st}

	c.Set(ctx, "fresh", []byte("a"), time.Hour)
	c.Set(ctx, "gone", []byte("b"), -time.Second)
	if v, ok := c.Get(ctx, "fresh"); !ok || string(v) != "a" {
		t.Fatalf("fresh = %q, %v", v, ok)
	}
	if _, ok := c.Get(ctx, "gone"); ok {
		t.Fatal("expired value returned")
	}
	c.Set(ctx, "fresh", []byte("c"), time.Hour)
	must(t, st.PurgeMetadataCache(ctx))
	var rows int
	must(t, st.DB.QueryRow(`SELECT COUNT(*) FROM metadata_cache`).Scan(&rows))
	if v, ok := c.Get(ctx, "fresh"); rows != 1 || !ok || string(v) != "c" {
		t.Fatalf("after purge: %d rows, fresh = %q, %v", rows, v, ok)
	}
}
