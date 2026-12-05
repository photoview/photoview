package resolvers

// Helper functions for scanner.go, kept in a separate file (not the
// gqlgen-managed resolver file) since gqlgen's codegen doesn't recognize
// non-resolver top-level declarations and will otherwise comment them out
// on the next `go generate` as "unknown code".

import (
	"fmt"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/scanner/scanner_queue"
	"gorm.io/gorm"
)

// maxQueuedLimit caps scannerQueueStatus's queuedLimit: every listed job
// resolves its album's breadcrumb, and the settings page polls the query.
const maxQueuedLimit = 100

// getScannerQueueStatus is a seam over scanner_queue.GetQueueStatus so tests
// can exercise ScannerQueueStatus's permission filtering without touching the
// real, process-global scanner queue, which starts a background worker
// goroutine on first use.
var getScannerQueueStatus = scanner_queue.GetQueueStatus

// getFinishedAlbumIDs is a seam over scanner_queue.FinishedAlbumIDs, for the
// same reason.
var getFinishedAlbumIDs = scanner_queue.FinishedAlbumIDs

// cancelScanJob is a seam over scanner_queue.CancelJob, for the same reason.
var cancelScanJob = scanner_queue.CancelJob

// cancelAllScanJobs is a seam over scanner_queue.CancelAllJobs, for the same
// reason.
var cancelAllScanJobs = scanner_queue.CancelAllJobs

// ownedAlbumIDs returns the IDs of every album the user owns: the albums
// listed for them in user_albums and everything below those. It is the set
// User.OwnsAlbum tests one album against - an album is owned when it or one of
// its ancestors is listed - computed once, so a whole queue can be filtered
// without a query per job. UNION rather than UNION ALL ends the walk on a
// cyclic parent chain and keeps an album reachable twice from appearing twice.
func ownedAlbumIDs(db *gorm.DB, user *models.User) (map[int]struct{}, error) {
	var ids []int
	err := db.Raw(`
		WITH RECURSIVE owned_albums AS (
			SELECT album_id AS id FROM user_albums WHERE user_id = ?
			UNION
			SELECT child.id FROM albums AS child
				JOIN owned_albums ON child.parent_album_id = owned_albums.id
		)
		SELECT id FROM owned_albums
	`, user.ID).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("get albums owned by user %d: %w", user.ID, err)
	}

	owned := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		owned[id] = struct{}{}
	}

	return owned, nil
}
