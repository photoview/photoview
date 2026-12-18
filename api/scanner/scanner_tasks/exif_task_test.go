package scanner_tasks_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/scanner/scanner_tasks"
	"github.com/photoview/photoview/api/test_utils"
)

func TestMain(m *testing.M) {
	test_utils.IntegrationTestRun(m)
}

// The EXIF date of sample1_nef.jpg, stored as a wall-clock time labelled UTC.
var sampleExifDate = time.Date(2008, 3, 15, 7, 44, 21, 490_000_000, time.UTC)

// A date like the file modification time that the scanner stores first.
var fileDate = time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

var samplePath = test_utils.PathFromAPIRoot("scanner", "externaltools", "exif", "test_data", "sample1_nef.jpg")

// copySample copies the sample into a temporary directory, because the path of
// a media must be unique.
func copySample(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	data, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func createMedia(t *testing.T, db *gorm.DB, albumID int, path string, dateShot time.Time) models.Media {
	t.Helper()
	media := models.Media{
		Title:    filepath.Base(path),
		Path:     path,
		AlbumID:  albumID,
		DateShot: dateShot,
	}
	require.NoError(t, db.Create(&media).Error)
	return media
}

func reload(t *testing.T, db *gorm.DB, id int) models.Media {
	t.Helper()
	var reloaded models.Media
	require.NoError(t, db.First(&reloaded, id).Error)
	return reloaded
}

func TestSaveEXIFStoresDateShot(t *testing.T) {
	db := test_utils.DatabaseTest(t)

	album := models.Album{Title: "album", Path: filepath.Dir(samplePath)}
	require.NoError(t, db.Save(&album).Error)

	t.Run("date differs from EXIF", func(t *testing.T) {
		media := createMedia(t, db, album.ID, samplePath, fileDate)

		require.NoError(t, scanner_tasks.SaveEXIF(db, &media))
		assert.True(t, media.DateShot.Equal(sampleExifDate), "in-memory date: %v", media.DateShot)

		// Reload: checking only the in-memory struct is what let the bug through.
		reloaded := reload(t, db, media.ID)
		assert.True(t, reloaded.DateShot.Equal(sampleExifDate), "stored date: %v", reloaded.DateShot)
		assert.NotNil(t, reloaded.ExifID)
		// Media.BeforeSave runs on the ID-only copy, too; its path hash must not reach the row.
		assert.Equal(t, models.MD5Hash(samplePath), reloaded.PathHash)
	})

	t.Run("date already equals EXIF", func(t *testing.T) {
		media := createMedia(t, db, album.ID, copySample(t, "sample_equal.jpg"), sampleExifDate)

		require.NoError(t, scanner_tasks.SaveEXIF(db, &media))
		assert.True(t, media.DateShot.Equal(sampleExifDate), "in-memory date: %v", media.DateShot)

		reloaded := reload(t, db, media.ID)
		assert.True(t, reloaded.DateShot.Equal(sampleExifDate), "stored date: %v", reloaded.DateShot)
	})

	t.Run("failed update keeps the old date in memory", func(t *testing.T) {
		media := createMedia(t, db, album.ID, copySample(t, "sample_fail.jpg"), fileDate)

		// Fail only the date update, not the update that links the EXIF row.
		// The error comes after gorm:update, like a failing query: GORM has
		// already assigned the value to the model there, and the default
		// transaction rolls the row back.
		const callbackName = "test:fail_date_shot_update"
		require.NoError(t, db.Callback().Update().After("gorm:update").Before("gorm:after_update").Register(callbackName, func(tx *gorm.DB) {
			if values, ok := tx.Statement.Dest.(map[string]any); ok {
				if _, ok := values["date_shot"]; ok {
					_ = tx.AddError(errors.New("injected failure"))
				}
			}
		}))
		t.Cleanup(func() { _ = db.Callback().Update().Remove(callbackName) })

		err := scanner_tasks.SaveEXIF(db, &media)
		require.ErrorContains(t, err, "injected failure")
		assert.True(t, media.DateShot.Equal(fileDate), "in-memory date: %v", media.DateShot)

		reloaded := reload(t, db, media.ID)
		assert.True(t, reloaded.DateShot.Equal(fileDate), "stored date: %v", reloaded.DateShot)
	})
}
