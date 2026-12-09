package scanner_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/scanner"
	"github.com/photoview/photoview/api/scanner/scanner_cache"
	"github.com/photoview/photoview/api/scanner/scanner_task"
	"github.com/photoview/photoview/api/test_utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestScanAlbumCancel cancels the scan of an album with the photos a.jpg and
// b.jpg at different points. The album also has a database row for gone.jpg,
// which is not on disk: the cleanup after a complete scan deletes it, and a
// cancelled scan must not get that far.
func TestScanAlbumCancel(t *testing.T) {
	tests := []struct {
		name string
		// The scan is cancelled while it saves a row for the cancelAt-th photo
		// to this table: media while looking for photos, media_urls while
		// processing them. Empty: not cancelled.
		cancelTable string
		cancelAt    int

		wantMedia     []string
		wantProcessed []string
	}{
		{
			name:          "not cancelled",
			wantMedia:     []string{"a.jpg", "b.jpg"},
			wantProcessed: []string{"a.jpg", "b.jpg"},
		},
		{
			name:        "while looking for photos",
			cancelTable: "media", cancelAt: 1,
			wantMedia:     []string{"a.jpg", "gone.jpg"},
			wantProcessed: []string{},
		},
		{
			name:        "while processing the first photo",
			cancelTable: "media_urls", cancelAt: 1,
			wantMedia:     []string{"a.jpg", "b.jpg", "gone.jpg"},
			wantProcessed: []string{"a.jpg"},
		},
		{
			name:        "while processing the last photo",
			cancelTable: "media_urls", cancelAt: 2,
			wantMedia:     []string{"a.jpg", "b.jpg", "gone.jpg"},
			wantProcessed: []string{"a.jpg", "b.jpg"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test_utils.FilesystemTest(t)
			db := test_utils.DatabaseTest(t)

			photo, err := os.ReadFile("./test_media/real_media/jpeg.jpg")
			require.NoError(t, err)
			dir := t.TempDir()
			for _, name := range []string{"a.jpg", "b.jpg"} {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), photo, 0o600))
			}

			album := models.Album{Title: "album", Path: dir}
			require.NoError(t, db.Save(&album).Error)
			gone := models.Media{Title: "gone.jpg", Path: filepath.Join(dir, "gone.jpg"), AlbumID: album.ID}
			require.NoError(t, db.Save(&gone).Error)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			if test.cancelTable != "" {
				const callback = "test:cancel_scan"
				seen := make(map[int]struct{})
				require.NoError(t, db.Callback().Create().After("gorm:create").Register(callback, func(tx *gorm.DB) {
					if tx.Statement.Table != test.cancelTable {
						return
					}
					switch row := tx.Statement.Dest.(type) {
					case *models.Media:
						seen[row.ID] = struct{}{}
					case *models.MediaURL:
						seen[row.MediaID] = struct{}{}
					}
					if len(seen) == test.cancelAt {
						cancel()
					}
				}))
				t.Cleanup(func() { assert.NoError(t, db.Callback().Create().Remove(callback)) })
			}

			cache := scanner_cache.MakeAlbumCache()
			cache.InsertAlbumIgnore(dir, []string{})
			err = scanner.ScanAlbum(scanner_task.NewTaskContext(ctx, db, &album, cache))
			if test.cancelTable == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, context.Canceled)
			}

			var media []models.Media
			require.NoError(t, db.Preload("MediaURL").Where("album_id = ?", album.ID).Find(&media).Error)
			gotMedia, gotProcessed := []string{}, []string{}
			for _, m := range media {
				gotMedia = append(gotMedia, m.Title)
				if len(m.MediaURL) == 0 {
					continue
				}
				gotProcessed = append(gotProcessed, m.Title)

				// The photo the scan was cancelled on is finished, not left
				// half processed.
				purposes := []models.MediaPurpose{}
				for _, url := range m.MediaURL {
					purposes = append(purposes, url.Purpose)
				}
				assert.ElementsMatch(t, []models.MediaPurpose{models.MediaOriginal, models.PhotoThumbnail}, purposes, m.Title)
			}
			assert.ElementsMatch(t, test.wantMedia, gotMedia)
			assert.ElementsMatch(t, test.wantProcessed, gotProcessed)
		})
	}
}
