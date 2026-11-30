package database_test

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestFreshInitSeedsRandomSubThronePath(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	db := database.GetDB()

	pattern := regexp.MustCompile(`^/[0-9a-z]{16}/$`)
	seen := make(map[string]string, 4)
	for _, key := range []string{"subPath", "subJsonPath", "subClashPath", "subThronePath"} {
		var row model.Setting
		if err := db.Where("key = ?", key).First(&row).Error; err != nil {
			t.Fatalf("expected seeded %s: %v", key, err)
		}
		if !pattern.MatchString(row.Value) {
			t.Fatalf("%s = %q, want /<16 lowercase alphanumeric>/", key, row.Value)
		}
		if prev, dup := seen[row.Value]; dup {
			t.Fatalf("%s and %s share value %q", prev, key, row.Value)
		}
		seen[row.Value] = key
	}
}
