package scanner_tasks_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/scanner/scanner_tasks"
	"github.com/photoview/photoview/api/test_utils"
)

func TestMain(m *testing.M) {
	test_utils.IntegrationTestRun(m)
}

// The EXIF date of sample1_nef.jpg, stored as a wall-clock time labelled UTC.
var sampleExifDate = time.Date(2008, 3, 15, 7, 44, 21, 490_000_000, time.UTC)

func TestSaveEXIFStoresDateShot(t *testing.T) {
	db := test_utils.DatabaseTest(t)

	album := models.Album{Title: "album", Path: test_utils.PathFromAPIRoot("scanner", "externaltools", "exif", "test_data")}
	require.NoError(t, db.Save(&album).Error)

	samplePath := test_utils.PathFromAPIRoot("scanner", "externaltools", "exif", "test_data", "sample1_nef.jpg")

	t.Run("date differs from EXIF", func(t *testing.T) {
		media := models.Media{
			Title:    "sample1_nef.jpg",
			Path:     samplePath,
			AlbumID:  album.ID,
			DateShot: time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC), // like a file modification time
		}
		require.NoError(t, db.Create(&media).Error)

		require.NoError(t, scanner_tasks.SaveEXIF(db, &media))
		assert.True(t, media.DateShot.Equal(sampleExifDate), "in-memory date: %v", media.DateShot)

		// Reload: checking only the in-memory struct is what let the bug through.
		var reloaded models.Media
		require.NoError(t, db.First(&reloaded, media.ID).Error)
		assert.True(t, reloaded.DateShot.Equal(sampleExifDate), "stored date: %v", reloaded.DateShot)
		assert.NotNil(t, reloaded.ExifID)
	})

	t.Run("date already equals EXIF", func(t *testing.T) {
		// A copy, because the path of a media must be unique.
		copyPath := filepath.Join(t.TempDir(), "sample1_nef_copy.jpg")
		data, err := os.ReadFile(samplePath)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(copyPath, data, 0o600))

		media := models.Media{
			Title:    "sample1_nef_copy.jpg",
			Path:     copyPath,
			AlbumID:  album.ID,
			DateShot: sampleExifDate,
		}
		require.NoError(t, db.Create(&media).Error)

		require.NoError(t, scanner_tasks.SaveEXIF(db, &media))
		assert.True(t, media.DateShot.Equal(sampleExifDate), "in-memory date: %v", media.DateShot)

		var reloaded models.Media
		require.NoError(t, db.First(&reloaded, media.ID).Error)
		assert.True(t, reloaded.DateShot.Equal(sampleExifDate), "stored date: %v", reloaded.DateShot)
	})
}
