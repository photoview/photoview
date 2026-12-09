package resolvers

import (
	"context"
	"fmt"
	"testing"

	"github.com/photoview/photoview/api/graphql/auth"
	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/test_utils"
	"github.com/stretchr/testify/assert"
	"gorm.io/gorm"
)

func TestScannerQueueVisibilityAndCancel(t *testing.T) {
	db := test_utils.DatabaseTest(t)

	ownedAlbum := models.Album{Title: "owned", Path: "/photos/owned"}
	assert.NoError(t, db.Save(&ownedAlbum).Error)
	// Owned through its parent only, the way OwnsAlbum allows.
	ownedChild := models.Album{Title: "owned child", Path: "/photos/owned/child", ParentAlbumID: &ownedAlbum.ID}
	assert.NoError(t, db.Save(&ownedChild).Error)
	foreignAlbum := models.Album{Title: "foreign", Path: "/photos/foreign"}
	assert.NoError(t, db.Save(&foreignAlbum).Error)
	foreignQueued := make([]models.Album, 3)
	for i := range foreignQueued {
		foreignQueued[i] = models.Album{Title: "foreign queued", Path: fmt.Sprintf("/photos/foreign/%d", i)}
		assert.NoError(t, db.Save(&foreignQueued[i]).Error)
	}

	owner, err := models.RegisterUser(db, "queue_owner", nil, false)
	assert.NoError(t, err)
	assert.NoError(t, db.Model(&owner).Association("Albums").Append(&ownedAlbum))

	admin, err := models.RegisterUser(db, "queue_admin", nil, true)
	assert.NoError(t, err)

	origStatus := getScannerQueueStatus
	getScannerQueueStatus = func() ([]models.ScannerQueueItem, []int) {
		items := []models.ScannerQueueItem{
			{Album: &ownedAlbum, Status: models.ScannerJobStatusRunning},
			{Album: &foreignAlbum, Status: models.ScannerJobStatusQueued},
			{Album: &ownedChild, Status: models.ScannerJobStatusQueued},
		}
		for i := range foreignQueued {
			items = append(items, models.ScannerQueueItem{Album: &foreignQueued[i], Status: models.ScannerJobStatusQueued})
		}
		return items, []int{ownedChild.ID, foreignAlbum.ID, foreignQueued[0].ID}
	}
	t.Cleanup(func() { getScannerQueueStatus = origStatus })

	cancelled := make([]int, 0)
	origCancel := cancelScanJob
	cancelScanJob = func(albumID int) bool {
		cancelled = append(cancelled, albumID)
		return true
	}
	t.Cleanup(func() { cancelScanJob = origCancel })

	var cancelledSet map[int]struct{}
	origCancelJobs := cancelScanJobs
	cancelScanJobs = func(albumIDs map[int]struct{}) int {
		cancelledSet = albumIDs
		return 2
	}
	t.Cleanup(func() { cancelScanJobs = origCancelJobs })

	allCancelled := 0
	origCancelAll := cancelAllScanJobs
	cancelAllScanJobs = func() int {
		allCancelled++
		return 7
	}
	t.Cleanup(func() { cancelAllScanJobs = origCancelAll })

	q := &queryResolver{Resolver: &Resolver{database: db}}
	m := &mutationResolver{Resolver: &Resolver{database: db}}

	albumIDs := func(status *models.ScannerQueueStatus) []int {
		ids := make([]int, 0, len(status.Jobs))
		for _, job := range status.Jobs {
			ids = append(ids, job.Album.ID)
		}
		return ids
	}

	t.Run("a user only sees, and counts, jobs for albums they own", func(t *testing.T) {
		status, err := q.ScannerQueueStatus(auth.AddUserToContext(context.Background(), owner), 20)
		assert.NoError(t, err)
		assert.Equal(t, []int{ownedAlbum.ID, ownedChild.ID}, albumIDs(status))
		assert.Equal(t, models.ScannerJobStatusRunning, status.Jobs[0].Status)
		assert.Equal(t, 1, status.RunningCount)
		assert.Equal(t, 1, status.QueuedCount)
		assert.Equal(t, 1, status.FinishedCount)
	})

	t.Run("a user who owns nothing sees nothing", func(t *testing.T) {
		stranger, err := models.RegisterUser(db, "queue_stranger", nil, false)
		assert.NoError(t, err)

		status, err := q.ScannerQueueStatus(auth.AddUserToContext(context.Background(), stranger), 20)
		assert.NoError(t, err)
		assert.Empty(t, status.Jobs)
		assert.Zero(t, status.RunningCount+status.QueuedCount+status.FinishedCount)
	})

	t.Run("an admin sees every job", func(t *testing.T) {
		status, err := q.ScannerQueueStatus(auth.AddUserToContext(context.Background(), admin), 20)
		assert.NoError(t, err)
		assert.Len(t, status.Jobs, 6)
		assert.Equal(t, 1, status.RunningCount)
		assert.Equal(t, 5, status.QueuedCount)
		assert.Equal(t, 3, status.FinishedCount)
	})

	t.Run("queued jobs past the limit are counted but not listed", func(t *testing.T) {
		status, err := q.ScannerQueueStatus(auth.AddUserToContext(context.Background(), admin), 2)
		assert.NoError(t, err)
		assert.Equal(t, []int{ownedAlbum.ID, foreignAlbum.ID, ownedChild.ID}, albumIDs(status),
			"running jobs are always listed, then the first queued ones")
		assert.Equal(t, 5, status.QueuedCount)

		status, err = q.ScannerQueueStatus(auth.AddUserToContext(context.Background(), admin), 0)
		assert.NoError(t, err)
		assert.Equal(t, []int{ownedAlbum.ID}, albumIDs(status))
		assert.Equal(t, 5, status.QueuedCount)
	})

	t.Run("a limit out of range is refused", func(t *testing.T) {
		for _, limit := range []int{-1, maxQueuedLimit + 1} {
			_, err := q.ScannerQueueStatus(auth.AddUserToContext(context.Background(), admin), limit)
			assert.Error(t, err, "limit %d", limit)
		}
	})

	t.Run("cancelling someone else's job is refused", func(t *testing.T) {
		cancelled = cancelled[:0]

		_, err := m.CancelScanJob(auth.AddUserToContext(context.Background(), owner), foreignAlbum.ID)
		assert.Error(t, err)
		assert.Empty(t, cancelled, "a denied request must not reach the queue")
	})

	t.Run("an owner and an admin can cancel a job", func(t *testing.T) {
		for _, test := range []struct {
			user  *models.User
			album models.Album
		}{{owner, ownedChild}, {admin, foreignAlbum}} {
			cancelled = cancelled[:0]

			ok, err := m.CancelScanJob(auth.AddUserToContext(context.Background(), test.user), test.album.ID)
			assert.NoError(t, err)
			assert.True(t, ok)
			assert.Equal(t, []int{test.album.ID}, cancelled)
		}
	})

	t.Run("cancelling the job of an unknown album fails", func(t *testing.T) {
		cancelled = cancelled[:0]

		_, err := m.CancelScanJob(auth.AddUserToContext(context.Background(), admin), 999999)
		assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
		assert.Empty(t, cancelled)
	})

	t.Run("without a user nothing is shown or cancelled", func(t *testing.T) {
		cancelled, cancelledSet, allCancelled = cancelled[:0], nil, 0

		_, err := q.ScannerQueueStatus(context.Background(), 20)
		assert.ErrorIs(t, err, auth.ErrUnauthorized)
		_, err = m.CancelScanJob(context.Background(), ownedAlbum.ID)
		assert.ErrorIs(t, err, auth.ErrUnauthorized)
		_, err = m.CancelAllScanJobs(context.Background())
		assert.ErrorIs(t, err, auth.ErrUnauthorized)

		assert.Empty(t, cancelled)
		assert.Nil(t, cancelledSet)
		assert.Zero(t, allCancelled)
	})

	t.Run("a failed ownership lookup shows and cancels nothing", func(t *testing.T) {
		cancelledSet, allCancelled = nil, 0

		// The database refuses to run a query under a cancelled context.
		ctx, cancel := context.WithCancel(auth.AddUserToContext(context.Background(), owner))
		cancel()

		status, err := q.ScannerQueueStatus(ctx, 20)
		assert.ErrorIs(t, err, context.Canceled)
		assert.Nil(t, status)
		_, err = m.CancelAllScanJobs(ctx)
		assert.ErrorIs(t, err, context.Canceled)

		assert.Nil(t, cancelledSet)
		assert.Zero(t, allCancelled)
	})

	t.Run("cancel all only reaches a user's own jobs", func(t *testing.T) {
		count, err := m.CancelAllScanJobs(auth.AddUserToContext(context.Background(), owner))
		assert.NoError(t, err)
		assert.Equal(t, 2, count)
		assert.Equal(t, map[int]struct{}{ownedAlbum.ID: {}, ownedChild.ID: {}}, cancelledSet)
		assert.Zero(t, allCancelled, "a non-admin must not clear the whole queue")
	})

	t.Run("an admin clears the whole queue in one go", func(t *testing.T) {
		count, err := m.CancelAllScanJobs(auth.AddUserToContext(context.Background(), admin))
		assert.NoError(t, err)
		assert.Equal(t, 7, count)
		assert.Equal(t, 1, allCancelled)
	})
}
