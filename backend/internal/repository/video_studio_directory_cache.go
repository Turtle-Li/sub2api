package repository

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"sync/atomic"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const videoDirectoryCacheLimit = 64
const videoDirectoryMaxCardBytes = 128 << 10

type videoDirectoryCard struct {
	revision int64
	group    *service.Group
}
type videoDirectorySnapshot struct {
	entries  map[int64]videoDirectoryCard
	versions string
}
type videoDirectoryCache struct {
	current atomic.Pointer[videoDirectorySnapshot]
	mu      sync.Mutex
}

var emptyVideoDirectory = &videoDirectorySnapshot{versions: "{}"}

func (c *videoDirectoryCache) snapshot() *videoDirectorySnapshot {
	if s := c.current.Load(); s != nil {
		return s
	}
	return emptyVideoDirectory
}

// The database evaluates the caller's permissions AND compares revisions in
// one statement. A NULL payload is only a hit against the exact snapshot sent
// with that statement, not a grant to serve whatever is currently in memory.
func (c *videoDirectoryCache) resolve(sent *videoDirectorySnapshot, id, revision int64, raw []byte) (*service.Group, error) {
	if e := sent.entries[id]; e.group != nil && e.revision == revision {
		return e.group, nil
	}
	if len(raw) == 0 {
		return nil, errors.New("video directory revision without matching card")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cur := c.snapshot()
	e := cur.entries[id]
	if e.group != nil && e.revision == revision {
		return e.group, nil
	}
	var row dbent.Group
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, err
	}
	if row.ID != id {
		return nil, errors.New("video directory card mismatch")
	}
	g := groupEntityToService(&row)
	if len(raw) > videoDirectoryMaxCardBytes || e.revision > revision {
		return g, nil
	}
	entries := maps.Clone(cur.entries)
	if entries == nil {
		entries = make(map[int64]videoDirectoryCard)
	}
	if e.group == nil && len(entries) >= videoDirectoryCacheLimit {
		var oldestID int64
		for k, entry := range entries {
			if oldestID == 0 || entry.revision < entries[oldestID].revision {
				oldestID = k
			}
		}
		delete(entries, oldestID)
	}
	entries[id] = videoDirectoryCard{revision, g}
	versions := make(map[int64]int64, len(entries))
	for k, v := range entries {
		versions[k] = v.revision
	}
	encoded, err := json.Marshal(versions)
	if err != nil {
		return nil, err
	}
	c.current.Store(&videoDirectorySnapshot{entries, string(encoded)})
	return g, nil
}

func (r *apiKeyRepository) WarmVideoStudioDirectory(ctx context.Context, id int64) (retErr error) {
	snap := r.videoDirectory.snapshot()
	rows, err := r.sql.QueryContext(ctx, `SELECT group_id,revision,card FROM video_studio_price_directory WHERE ($1::bigint=0 OR group_id=$1) AND revision IS DISTINCT FROM ($2::jsonb->>group_id::text)::bigint ORDER BY group_id LIMIT $3`, id, snap.versions, videoDirectoryCacheLimit)
	if err != nil {
		return err
	}
	defer closeVideoCatalogueRows(rows, &retErr)
	for rows.Next() {
		var gid, rev int64
		var raw []byte
		if err := rows.Scan(&gid, &rev, &raw); err != nil {
			return err
		}
		if _, err := r.videoDirectory.resolve(snap, gid, rev, raw); err != nil {
			return err
		}
	}
	return rows.Err()
}
