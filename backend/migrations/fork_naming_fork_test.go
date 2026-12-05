package migrations

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func loadMigrationManifestSet(t *testing.T, relPath string) map[string]struct{} {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(relPath))
	require.NoError(t, err)
	out := make(map[string]struct{})
	for _, line := range strings.Split(string(data), "\n") {
		name := strings.TrimSpace(line)
		if name != "" {
			out[name] = struct{}{}
		}
	}
	return out
}

func TestEmbeddedForkMigrationNaming(t *testing.T) {
	allFiles, err := fs.Glob(FS, "*.sql")
	require.NoError(t, err)

	historical := loadMigrationManifestSet(t, filepath.Join("..", "..", "scripts", "fork", "historical_fork_migrations.txt"))
	upstream := loadMigrationManifestSet(t, filepath.Join("..", "..", "scripts", "fork", "upstream_migrations_manifest.txt"))
	require.LessOrEqual(t, len(historical), 83, "historical_fork_migrations.txt may only shrink")
	require.NotEmpty(t, upstream)

	pattern := regexp.MustCompile(`^fork_([0-9]{12})_[a-z0-9_]+(?:_notx)?\.sql$`)
	seen := make(map[string]string)
	for _, file := range allFiles {
		if strings.HasPrefix(file, "fork_") {
			parts := pattern.FindStringSubmatch(file)
			require.Len(t, parts, 2, file)
			stamp, err := time.Parse("200601021504", parts[1])
			require.NoError(t, err, file)
			require.NotZero(t, stamp.Year(), file)
			require.NotContains(t, seen, parts[1], file)
			seen[parts[1]] = file
			continue
		}
		_, inHistorical := historical[file]
		_, inUpstream := upstream[file]
		require.True(t, inHistorical || inUpstream, "non-fork migration %q is not in frozen upstream or historical manifests; new fork migrations must use fork_YYYYMMDDHHMM_<description>.sql", file)
	}
}
