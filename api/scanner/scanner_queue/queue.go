package scanner_queue

import (
	"context"
	stderrors "errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/graphql/notification"
	"github.com/photoview/photoview/api/scanner"
	"github.com/photoview/photoview/api/scanner/scanner_cache"
	"github.com/photoview/photoview/api/scanner/scanner_task"
	"github.com/photoview/photoview/api/scanner/scanner_utils"
	"github.com/photoview/photoview/api/utils"
	"github.com/pkg/errors"
	"gorm.io/gorm"
)

const globalScannerProgress = "global-scanner-progress"

// ScannerJob describes a job on the queue to be run by the scanner over a single album
type ScannerJob struct {
	ctx scanner_task.TaskContext
	// cancel stops this job: an up_next job is simply dropped, an
	// in_progress job finishes processing its current file and then exits
	// early instead of continuing to the next one.
	cancel context.CancelFunc
	// id uniquely identifies this job, distinct from its album ID - a
	// cancelled in_progress job stays on the queue until it exits on its
	// own (see jobOnQueue), so a restart of the same album can be
	// in_progress at the same time. Matching by id when a finished job
	// removes itself ensures it only ever removes its own entry.
	id uint64
	// album *models.Album
	// cache *scanner_cache.AlbumScannerCache
}

var nextScannerJobID uint64

func NewScannerJob(ctx scanner_task.TaskContext, cancel context.CancelFunc) ScannerJob {
	return ScannerJob{
		ctx:    ctx,
		cancel: cancel,
		id:     atomic.AddUint64(&nextScannerJobID, 1),
	}
}

func (job *ScannerJob) Run(db *gorm.DB) {
	err := scanner.ScanAlbum(job.ctx)
	if err != nil && !errors.Is(err, context.Canceled) {
		scanner_utils.ScannerError(nil, "Failed to scan album: %v", err)
	}
}

type ScannerQueueSettings struct {
	max_concurrent_tasks int
}

type ScannerQueue struct {
	mutex       sync.Mutex
	idle_chan   chan bool
	in_progress []ScannerJob
	up_next     []ScannerJob
	// finished holds the album IDs of the jobs that ran to completion since
	// the queue last ran dry, so a progress display can say how far along
	// the current scan is. A job that failed counts too: it is done, and its
	// error is reported separately. addJob clears it when a new scan starts.
	finished []int
	// cancelled counts the jobs cancelled during the current scan, so its end
	// is not announced as if everything had been scanned. addJob resets it
	// together with finished.
	cancelled  int
	db         *gorm.DB
	settings   ScannerQueueSettings
	close_chan *chan bool
	running    bool
}

var global_scanner_queue ScannerQueue

func InitializeScannerQueue(db *gorm.DB) error {

	var concurrentWorkers int
	{
		site_info, err := models.GetSiteInfo(db)
		if err != nil {
			return errors.Wrap(err, "get current workers from database")
		}
		concurrentWorkers = site_info.ConcurrentWorkers
	}

	log.Printf("Initializing scanner queue with %d workers", concurrentWorkers)

	global_scanner_queue = ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: make([]ScannerJob, 0),
		up_next:     make([]ScannerJob, 0),
		db:          db,
		settings:    ScannerQueueSettings{max_concurrent_tasks: concurrentWorkers},
		close_chan:  nil,
		running:     true,
	}

	go global_scanner_queue.startBackgroundWorker()

	return nil
}

func CloseScannerQueue() {
	global_scanner_queue.CloseBackgroundWorker()
}

func ChangeScannerConcurrentWorkers(newMaxWorkers int) {
	global_scanner_queue.mutex.Lock()
	defer global_scanner_queue.mutex.Unlock()

	log.Printf("Scanner max concurrent workers changed to: %d", newMaxWorkers)
	global_scanner_queue.settings.max_concurrent_tasks = newMaxWorkers
}

func (queue *ScannerQueue) startBackgroundWorker() {

	notifyThrottle := utils.NewThrottle(500 * time.Millisecond)

	for {
		log.Println("Queue waiting")
		<-queue.idle_chan

		queue.mutex.Lock()
		shouldStop := queue.close_chan != nil && len(queue.in_progress) == 0 && len(queue.up_next) == 0
		queue.running = false
		queue.mutex.Unlock()

		if shouldStop {
			*queue.close_chan <- true
			break
		}

		queue.processQueue(&notifyThrottle)
	}

	log.Println("Scanner background worker stopped")
}

func (queue *ScannerQueue) CloseBackgroundWorker() {
	queue.mutex.Lock()
	closeChan := make(chan bool)
	queue.close_chan = &closeChan
	queue.mutex.Unlock()

	queue.notify()

	log.Println("Waiting for scanner background worker to finish all jobs...")
	<-closeChan
}

// nextRunnableJob returns the index in up_next of the first job whose album is
// not already being scanned, or -1 if every queued job would collide with one.
//
// The collision that matters is with a cancelled job: it stays in in_progress
// until it finishes the file it is on, and a restart for the same album is
// deliberately allowed onto the queue while that happens. Starting it right
// away would leave two scans working the same album, and the same file, at
// once. Leaving it queued costs at most the one file the old job still has to
// finish - removeFinishedJob notifies the queue, which then picks it up.
//
// Queue must be locked prior to calling this function.
func (queue *ScannerQueue) nextRunnableJob() int {
	for i, job := range queue.up_next {
		albumID := job.ctx.GetAlbum().ID

		busy := false
		for _, running := range queue.in_progress {
			if running.ctx.GetAlbum().ID == albumID {
				busy = true

				break
			}
		}

		if !busy {
			return i
		}
	}

	return -1
}

// takeQueuedJob removes the job at index from up_next and returns it, keeping
// the order of the others. It closes the gap from the front: the jobs skipped by
// nextRunnableJob are few, while the rest of the queue can be thousands long.
//
// Queue must be locked prior to calling this function.
func (queue *ScannerQueue) takeQueuedJob(index int) ScannerJob {
	job := queue.up_next[index]
	copy(queue.up_next[1:index+1], queue.up_next[:index])
	queue.up_next[0] = ScannerJob{}
	queue.up_next = queue.up_next[1:]

	return job
}

func (queue *ScannerQueue) processQueue(notifyThrottle *utils.Throttle) {
	log.Println("Queue waiting for lock")
	queue.mutex.Lock()
	maxJobs := queue.settings.max_concurrent_tasks
	log.Printf("Queue running: in_progress: %d, max_tasks: %d, queue_len: %d\n", len(queue.in_progress), maxJobs, len(queue.up_next))

	for len(queue.in_progress) < maxJobs {
		next := queue.nextRunnableJob()
		if next < 0 {
			break
		}

		log.Println("Queue starting job")
		nextJob := queue.takeQueuedJob(next)
		queue.in_progress = append(queue.in_progress, nextJob)
		jobNum := len(queue.in_progress)

		go func() {
			log.Printf("Starting job %d/%d\n", jobNum, maxJobs)
			nextJob.Run(queue.db)
			log.Printf("Finished job %d/%d\n", jobNum, maxJobs)

			queue.removeFinishedJob(nextJob)

			queue.notify()
		}()
	}

	inProgressLength := len(queue.in_progress)
	upNextLength := len(queue.up_next)
	doneNotification := queue.doneNotification()

	queue.mutex.Unlock()

	if inProgressLength+upNextLength == 0 {
		notification.BroadcastNotification(doneNotification)
	} else {
		notifyThrottle.Trigger(func() {
			notification.BroadcastNotification(&models.Notification{
				Key:     globalScannerProgress,
				Type:    models.NotificationTypeMessage,
				Header:  "Scanning media",
				Content: fmt.Sprintf("%d jobs in progress\n%d jobs waiting", inProgressLength, upNextLength),
			})
		})
	}
}

// doneNotification returns the message that announces the end of the current
// scan: a success, unless jobs were cancelled and so not everything was scanned.
//
// Queue must be locked prior to calling this function.
func (queue *ScannerQueue) doneNotification() *models.Notification {
	if queue.cancelled > 0 {
		return &models.Notification{
			Key:     globalScannerProgress,
			Type:    models.NotificationTypeMessage,
			Header:  "Scanner stopped",
			Content: fmt.Sprintf("%d jobs finished\n%d jobs cancelled", len(queue.finished), queue.cancelled),
		}
	}

	return &models.Notification{
		Key:      globalScannerProgress,
		Type:     models.NotificationTypeMessage,
		Header:   "Scanner complete",
		Content:  "All jobs have been scanned",
		Positive: true,
	}
}

// removeFinishedJob removes finished from in_progress, matching by its unique
// id rather than its album ID - a cancelled in_progress job stays on the queue
// until it exits on its own, so a restart of the same album can be in_progress
// at the same time. Matching by album ID could remove the wrong entry, leaving
// a stale one behind that occupies a worker slot and reports RUNNING forever.
func (queue *ScannerQueue) removeFinishedJob(finished ScannerJob) {
	queue.mutex.Lock()
	defer queue.mutex.Unlock()

	for i, x := range queue.in_progress {
		if x.id == finished.id {
			queue.in_progress[i] = queue.in_progress[len(queue.in_progress)-1]
			queue.in_progress = queue.in_progress[0 : len(queue.in_progress)-1]
			break
		}
	}

	// A cancelled job stopped part-way and is no longer part of the scan's
	// total, so it does not count towards its progress either.
	if finished.ctx.Err() == nil {
		queue.finished = append(queue.finished, finished.ctx.GetAlbum().ID)
	}
}

// hasActiveJobs reports whether any job is queued or running and not
// cancelled.
//
// Queue must be locked prior to calling this function.
func (queue *ScannerQueue) hasActiveJobs() bool {
	if len(queue.up_next) > 0 {
		return true
	}
	for _, job := range queue.in_progress {
		if job.ctx.Err() == nil {
			return true
		}
	}

	return false
}

// Notifies the queue that the jobs has changed
func (queue *ScannerQueue) notify() bool {
	select {
	case queue.idle_chan <- true:
		return true
	default:
		return false
	}
}

func AddAllToQueue() error {

	var users []*models.User
	result := global_scanner_queue.db.Find(&users)
	if result.Error != nil {
		return errors.Wrap(result.Error, "get all users from database")
	}

	for _, user := range users {
		if err := AddUserToQueue(user); err != nil {
			return errors.Wrapf(err, "failed to add user for scanning (%d)", user.ID)
		}
	}

	return nil
}

// AddUserToQueue finds all root albums owned by the given user and adds them to the scanner queue.
// Function does not block.
func AddUserToQueue(user *models.User) error {
	albumCache := scanner_cache.MakeAlbumCache()
	albums, album_errors := scanner.FindAlbumsForUser(global_scanner_queue.db, user, albumCache)

	global_scanner_queue.mutex.Lock()
	for _, album := range albums {
		jobCtx, cancel := context.WithCancel(context.Background())
		job := NewScannerJob(scanner_task.NewTaskContext(jobCtx, global_scanner_queue.db, album, albumCache), cancel)
		global_scanner_queue.addJob(&job)
	}
	global_scanner_queue.mutex.Unlock()

	wrappedErrors := make([]error, len(album_errors))
	for i, err := range album_errors {
		wrappedErrors[i] = errors.Wrapf(err, "find albums for user (user_id: %d)", user.ID)
	}

	return stderrors.Join(wrappedErrors...)
}

// Queue should be locked prior to calling this function
func (queue *ScannerQueue) addJob(job *ScannerJob) error {
	if exists, err := queue.jobOnQueue(job); exists || err != nil {
		return err
	}
	// The first job onto an idle queue starts a new scan: what the previous
	// one finished or cancelled is not part of this one's progress.
	if !queue.hasActiveJobs() {
		queue.finished = nil
		queue.cancelled = 0
	}
	queue.up_next = append(queue.up_next, *job)
	queue.notify()

	return nil
}

// Queue should be locked prior to calling this function
func (queue *ScannerQueue) jobOnQueue(job *ScannerJob) (bool, error) {

	scannerJobs := append(queue.in_progress, queue.up_next...)

	for _, scannerJob := range scannerJobs {
		// A cancelled in_progress job stays in the slice until it finishes its
		// current file and exits on its own (see CancelJob) - ignore it here
		// so a restart isn't silently dropped while that exit is still
		// pending, which could take as long as one more file to process.
		if scannerJob.ctx.Err() != nil {
			continue
		}
		if scannerJob.ctx.GetAlbum().ID == job.ctx.GetAlbum().ID {
			return true, nil
		}
	}

	return false, nil
}

// GetQueueStatus returns the jobs currently running or waiting on this queue,
// one entry per album/sub-album, and the album IDs of the jobs of the current
// scan that are already done. Both come from one snapshot: read separately, a
// job finishing in between would be counted as running and as finished.
func (queue *ScannerQueue) GetQueueStatus() (items []models.ScannerQueueItem, finished []int) {
	queue.mutex.Lock()
	defer queue.mutex.Unlock()

	items = make([]models.ScannerQueueItem, 0, len(queue.in_progress)+len(queue.up_next))
	for _, job := range queue.in_progress {
		// A cancelled job sits here until it finishes its current file, and a
		// restart for the same album may already be running beside it.
		// Listing both would show the album twice and leave it ambiguous
		// which row a cancel refers to - and the dead one is on its way out
		// regardless, so there is nothing to say about it.
		if job.ctx.Err() != nil {
			continue
		}

		items = append(items, models.ScannerQueueItem{
			Album:  job.ctx.GetAlbum(),
			Status: models.ScannerJobStatusRunning,
		})
	}
	for _, job := range queue.up_next {
		items = append(items, models.ScannerQueueItem{
			Album:  job.ctx.GetAlbum(),
			Status: models.ScannerJobStatusQueued,
		})
	}
	return items, slices.Clone(queue.finished)
}

// GetQueueStatus returns a snapshot of the global scanner queue's jobs.
func GetQueueStatus() (items []models.ScannerQueueItem, finished []int) {
	return global_scanner_queue.GetQueueStatus()
}

// cancelJobs cancels every job, queued or running, whose album ID matches, in
// one pass over the queue. A queued job is removed immediately; a running job is
// signalled to stop and finishes processing its current file before exiting,
// rather than being interrupted mid-file - it removes itself from in_progress
// on that natural exit, same as any other completed job. Returns the number of
// jobs cancelled.
func (queue *ScannerQueue) cancelJobs(matches func(albumID int) bool) int {
	queue.mutex.Lock()
	defer queue.mutex.Unlock()

	cancelled := 0

	queue.up_next = slices.DeleteFunc(queue.up_next, func(job ScannerJob) bool {
		if !matches(job.ctx.GetAlbum().ID) {
			return false
		}
		job.cancel()
		cancelled++

		return true
	})

	for _, job := range queue.in_progress {
		// An already-cancelled job lingers here until it exits on its own, and
		// was counted when it was cancelled.
		if job.ctx.Err() != nil || !matches(job.ctx.GetAlbum().ID) {
			continue
		}
		job.cancel()
		cancelled++
	}

	queue.cancelled += cancelled

	return cancelled
}

// CancelJob cancels a specific album's scanner job, whether queued or
// currently running (see cancelJobs). Returns false if no matching job was
// found.
func (queue *ScannerQueue) CancelJob(albumID int) bool {
	return queue.cancelJobs(func(id int) bool { return id == albumID }) > 0
}

// CancelJob cancels a specific album's job on the global scanner queue.
func CancelJob(albumID int) bool {
	return global_scanner_queue.CancelJob(albumID)
}

// CancelJobs cancels the jobs of all the given albums, following the same
// semantics as CancelJob. Returns the number of jobs cancelled.
func (queue *ScannerQueue) CancelJobs(albumIDs map[int]struct{}) int {
	return queue.cancelJobs(func(id int) bool {
		_, ok := albumIDs[id]
		return ok
	})
}

// CancelJobs cancels the given albums' jobs on the global scanner queue.
func CancelJobs(albumIDs map[int]struct{}) int {
	return global_scanner_queue.CancelJobs(albumIDs)
}

// CancelAllJobs cancels every job currently on the queue, whether queued or
// running, following the same semantics as CancelJob. Returns the number of
// jobs cancelled.
func (queue *ScannerQueue) CancelAllJobs() int {
	return queue.cancelJobs(func(int) bool { return true })
}

// CancelAllJobs cancels every job on the global scanner queue.
func CancelAllJobs() int {
	return global_scanner_queue.CancelAllJobs()
}
