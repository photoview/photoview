package scanner_queue

import (
	"context"
	"flag"
	"slices"
	"testing"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/graphql/notification"
	"github.com/photoview/photoview/api/scanner/scanner_cache"
	"github.com/photoview/photoview/api/scanner/scanner_task"
	"github.com/photoview/photoview/api/utils"
)

var _ = flag.Bool("database", false, "run database integration tests")
var _ = flag.Bool("filesystem", false, "run filesystem integration tests")

func makeAlbumWithID(id int) *models.Album {
	var album models.Album
	album.ID = id

	return &album
}

func makeScannerJob(albumID int) ScannerJob {
	ctx, cancel := context.WithCancel(context.Background())
	return NewScannerJob(scanner_task.NewTaskContext(ctx, nil, makeAlbumWithID(albumID), scanner_cache.MakeAlbumCache()), cancel)
}

func TestScannerQueueAddJob(t *testing.T) {

	scannerJobs := []ScannerJob{
		makeScannerJob(100),
		makeScannerJob(20),
	}

	mockScannerQueue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: make([]ScannerJob, 0),
		up_next:     scannerJobs,
		db:          nil,
	}

	t.Run("add new job to scanner queue", func(t *testing.T) {
		newJob := makeScannerJob(42)

		startingJobs := len(mockScannerQueue.up_next)

		err := mockScannerQueue.addJob(&newJob)
		if err != nil {
			t.Errorf(".AddJob() returned an unexpected error: %s", err)
		}

		if len(mockScannerQueue.up_next) != startingJobs+1 {
			t.Errorf("Expected scanner queue length to be %d but got %d", startingJobs+1, len(mockScannerQueue.up_next))
		} else if mockScannerQueue.up_next[len(mockScannerQueue.up_next)-1].id != newJob.id {
			t.Errorf("Expected scanner queue to contain the job that was added: %+v", newJob)
		}

	})

	t.Run("add existing job to scanner queue", func(t *testing.T) {
		startingJobs := len(mockScannerQueue.up_next)

		job := makeScannerJob(20)
		err := mockScannerQueue.addJob(&job)
		if err != nil {
			t.Errorf(".AddJob() returned an unexpected error: %s", err)
		}

		if len(mockScannerQueue.up_next) != startingJobs {
			t.Errorf("Expected scanner queue length not to change: start length %d, new length %d", startingJobs, len(mockScannerQueue.up_next))
		}

	})
}

func TestScannerQueueJobOnQueue(t *testing.T) {

	scannerJobs := []ScannerJob{
		makeScannerJob(100),
		makeScannerJob(20),
	}

	mockScannerQueue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: make([]ScannerJob, 0),
		up_next:     scannerJobs,
		db:          nil,
	}

	onQueueTests := []struct {
		string
		bool
		ScannerJob
	}{
		{"album which owner is already on the queue", true, makeScannerJob(100)},
		{"album that is not on the queue", false, makeScannerJob(321)},
	}

	for _, test := range onQueueTests {
		t.Run(test.string, func(t *testing.T) {
			onQueue, err := mockScannerQueue.jobOnQueue(&test.ScannerJob)
			if err != nil {
				t.Error("Expected jobOnQueue not to return an error")
			} else if onQueue != test.bool {
				t.Fail()
			}
		})
	}

}

func TestScannerQueueGetQueueStatus(t *testing.T) {
	// A cancelled job winding down beside a restart of the same album: only
	// the live one belongs in the status.
	cancelledJob := makeScannerJob(100)
	cancelledJob.cancel()

	mockScannerQueue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: []ScannerJob{cancelledJob, makeScannerJob(100)},
		up_next:     []ScannerJob{makeScannerJob(20), makeScannerJob(42)},
		db:          nil,
	}

	items, _ := mockScannerQueue.GetQueueStatus()
	if len(items) != 3 {
		t.Fatalf("Expected 3 queue items, got %d", len(items))
	}

	if items[0].Album.ID != 100 || items[0].Status != models.ScannerJobStatusRunning {
		t.Errorf("Expected the in-progress album first and marked running, got %+v", items[0])
	}
	for _, item := range items[1:] {
		if item.Status != models.ScannerJobStatusQueued {
			t.Errorf("Expected album %d to be queued, got %s", item.Album.ID, item.Status)
		}
	}
}

func TestScannerQueueFinishedJobs(t *testing.T) {
	cancelledJob := makeScannerJob(7)
	doneJob := makeScannerJob(8)

	queue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: []ScannerJob{cancelledJob, doneJob},
		up_next:     []ScannerJob{makeScannerJob(9)},
	}

	cancelledJob.cancel()
	queue.removeFinishedJob(cancelledJob)
	queue.removeFinishedJob(doneJob)
	if _, got := queue.GetQueueStatus(); len(got) != 1 || got[0] != 8 {
		t.Fatalf("Expected only the job that ran to completion to count, got %v", got)
	}

	// Still the same scan while a job is waiting: adding to it keeps the count.
	job := makeScannerJob(10)
	queue.addJob(&job)
	if _, got := queue.GetQueueStatus(); len(got) != 1 {
		t.Fatalf("Expected a job added mid-scan to keep the progress, got %v", got)
	}

	// The same goes while the last job is still running.
	queue.up_next, queue.in_progress = nil, []ScannerJob{makeScannerJob(12)}
	job = makeScannerJob(13)
	queue.addJob(&job)
	if _, got := queue.GetQueueStatus(); len(got) != 1 {
		t.Fatalf("Expected a job added during the last one to keep the progress, got %v", got)
	}

	// Once the queue has run dry, the next job starts a new scan.
	queue.up_next, queue.in_progress = nil, nil
	next := makeScannerJob(11)
	queue.addJob(&next)
	if _, got := queue.GetQueueStatus(); len(got) != 0 {
		t.Fatalf("Expected a new scan to start from zero, got %v", got)
	}
}

func TestScannerQueueCancelJob(t *testing.T) {
	t.Run("cancelling a queued job removes it and cancels its context", func(t *testing.T) {
		queuedJob := makeScannerJob(20)
		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{makeScannerJob(100)},
			up_next:     []ScannerJob{queuedJob, makeScannerJob(42)},
			db:          nil,
		}

		if !mockScannerQueue.CancelJob(20) {
			t.Fatal("Expected CancelJob to return true for a queued job")
		}

		if len(mockScannerQueue.up_next) != 1 || mockScannerQueue.up_next[0].ctx.GetAlbum().ID != 42 {
			t.Errorf("Expected the queued job to be removed, up_next: %+v", mockScannerQueue.up_next)
		}

		if queuedJob.ctx.Err() == nil {
			t.Error("Expected the cancelled job's context to report an error")
		}
	})

	t.Run("cancelling a running job leaves it in place until it exits", func(t *testing.T) {
		runningJob := makeScannerJob(100)
		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{runningJob},
			up_next:     make([]ScannerJob, 0),
			db:          nil,
		}

		if !mockScannerQueue.CancelJob(100) {
			t.Fatal("Expected CancelJob to return true for a running job")
		}

		if len(mockScannerQueue.in_progress) != 1 {
			t.Errorf("Expected the running job to stay until it exits on its own, got %+v", mockScannerQueue.in_progress)
		}
		if runningJob.ctx.Err() == nil {
			t.Error("Expected the cancelled job's context to report an error")
		}
	})

	t.Run("cancelling skips an already-cancelled job for the same album", func(t *testing.T) {
		// jobOnQueue lets a restart start while the cancelled job is still
		// finishing its current file, so both are in_progress for a while.
		cancelledJob := makeScannerJob(100)
		cancelledJob.cancel()
		restartedJob := makeScannerJob(100)

		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{cancelledJob, restartedJob},
			up_next:     make([]ScannerJob, 0),
			db:          nil,
		}

		if !mockScannerQueue.CancelJob(100) {
			t.Fatal("Expected CancelJob to return true for the still-running restart")
		}

		if restartedJob.ctx.Err() == nil {
			t.Error("Expected the restarted job to be the one that got cancelled")
		}
	})

	t.Run("cancelling an unknown album returns false", func(t *testing.T) {
		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{makeScannerJob(100)},
			up_next:     []ScannerJob{makeScannerJob(20)},
			db:          nil,
		}

		if mockScannerQueue.CancelJob(999) {
			t.Error("Expected CancelJob to return false for an album with no matching job")
		}
	})
}

func TestScannerQueueCancelAllJobs(t *testing.T) {
	t.Run("cancels queued and running jobs and reports how many", func(t *testing.T) {
		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{makeScannerJob(100)},
			up_next:     []ScannerJob{makeScannerJob(20), makeScannerJob(42)},
			db:          nil,
		}

		if cancelled := mockScannerQueue.CancelAllJobs(); cancelled != 3 {
			t.Errorf("Expected 3 jobs to be cancelled, got %d", cancelled)
		}

		if len(mockScannerQueue.up_next) != 0 {
			t.Errorf("Expected up_next to be emptied, got %+v", mockScannerQueue.up_next)
		}
		if len(mockScannerQueue.in_progress) != 1 {
			t.Errorf("Expected in_progress to stay until jobs exit on their own, got %+v", mockScannerQueue.in_progress)
		}
	})

	t.Run("does not count a job that was already cancelled", func(t *testing.T) {
		cancelledJob := makeScannerJob(100)
		cancelledJob.cancel()

		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{cancelledJob, makeScannerJob(42)},
			up_next:     make([]ScannerJob, 0),
			db:          nil,
		}

		if cancelled := mockScannerQueue.CancelAllJobs(); cancelled != 1 {
			t.Errorf("Expected only the still-running job to be counted, got %d", cancelled)
		}
	})
}

func TestScannerQueueCancelJobs(t *testing.T) {
	ownRunning, foreignRunning := makeScannerJob(1), makeScannerJob(2)
	ownQueued, foreignQueued := makeScannerJob(3), makeScannerJob(4)

	queue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: []ScannerJob{ownRunning, foreignRunning},
		up_next:     []ScannerJob{ownQueued, foreignQueued},
	}

	// Album 5 is in the set but has no job.
	if got := queue.CancelJobs(map[int]struct{}{1: {}, 3: {}, 5: {}}); got != 2 {
		t.Errorf("Expected 2 jobs to be cancelled, got %d", got)
	}
	if ownRunning.ctx.Err() == nil || ownQueued.ctx.Err() == nil {
		t.Error("Expected the jobs of the given albums to be cancelled")
	}
	if foreignRunning.ctx.Err() != nil || foreignQueued.ctx.Err() != nil {
		t.Error("Expected the other albums' jobs to be left alone")
	}
	if len(queue.up_next) != 1 || queue.up_next[0].id != foreignQueued.id {
		t.Errorf("Expected only the other album to stay queued, up_next: %+v", queue.up_next)
	}
}

func TestScannerQueueDoneNotification(t *testing.T) {
	done, running := makeScannerJob(1), makeScannerJob(2)
	queue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: []ScannerJob{done, running},
		up_next:     []ScannerJob{makeScannerJob(3), makeScannerJob(4)},
	}

	queue.removeFinishedJob(done)
	queue.CancelAllJobs()
	queue.removeFinishedJob(running)

	got := queue.doneNotification()
	if got.Positive || got.Header != "Scanner stopped" || got.Content != "1 jobs finished\n3 jobs cancelled" {
		t.Errorf("Expected a cancelled scan not to be announced as complete, got %+v", got)
	}

	// The next scan is not affected by what was cancelled in this one.
	next := makeScannerJob(5)
	queue.addJob(&next)
	if got := queue.doneNotification(); !got.Positive || got.Header != "Scanner complete" {
		t.Errorf("Expected an uncancelled scan to be announced as complete, got %+v", got)
	}
}

func TestScannerQueueOneLiveJobPerAlbum(t *testing.T) {
	t.Run("a running job keeps a second job for the same album off the queue", func(t *testing.T) {
		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{makeScannerJob(100)},
			up_next:     make([]ScannerJob, 0),
			db:          nil,
		}

		duplicate := makeScannerJob(100)
		if err := mockScannerQueue.addJob(&duplicate); err != nil {
			t.Fatalf("addJob returned an error: %v", err)
		}

		// Without this, a queued and a running job would share an album and
		// there would be no telling which one a cancel refers to.
		if len(mockScannerQueue.up_next) != 0 {
			t.Errorf("Expected the duplicate to be rejected, up_next: %+v", mockScannerQueue.up_next)
		}
	})

	t.Run("a cancelled running job does not block a restart", func(t *testing.T) {
		cancelledJob := makeScannerJob(100)
		cancelledJob.cancel()

		mockScannerQueue := ScannerQueue{
			idle_chan:   make(chan bool, 1),
			in_progress: []ScannerJob{cancelledJob},
			up_next:     make([]ScannerJob, 0),
			db:          nil,
		}

		restart := makeScannerJob(100)
		if err := mockScannerQueue.addJob(&restart); err != nil {
			t.Fatalf("addJob returned an error: %v", err)
		}

		if len(mockScannerQueue.up_next) != 1 {
			t.Fatalf("Expected the restart to be queued, up_next: %+v", mockScannerQueue.up_next)
		}

		// The album is listed once, not twice: the dead job is on its way out
		// and has nothing left to report.
		status, _ := mockScannerQueue.GetQueueStatus()
		if len(status) != 1 {
			t.Fatalf("Expected one item for the album, got %+v", status)
		}
		if status[0].Status != models.ScannerJobStatusQueued {
			t.Errorf("Expected the live restart to be the one listed, got %v", status[0].Status)
		}
	})
}

func TestScannerQueueHoldsRestartUntilCancelledJobExits(t *testing.T) {
	cancelledJob := makeScannerJob(100)
	cancelledJob.cancel()

	restart := makeScannerJob(100)
	other := makeScannerJob(200)

	queue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: []ScannerJob{cancelledJob},
		up_next:     []ScannerJob{restart, other},
		db:          nil,
	}

	// The restart is allowed onto the queue while the cancelled job winds down
	// (see TestScannerQueueOneLiveJobPerAlbum), but starting it there would
	// leave two scans working the same album - and the same file - at once.
	if got := queue.nextRunnableJob(); got != 1 {
		t.Errorf("Expected the other album to run first, got index %d", got)
	}

	queue.up_next = []ScannerJob{restart}
	if got := queue.nextRunnableJob(); got != -1 {
		t.Errorf("Expected the restart to stay queued, got index %d", got)
	}

	// Once the cancelled job is actually out, the restart is free to run -
	// removeFinishedJob notifies the queue, which comes back through here.
	queue.removeFinishedJob(cancelledJob)
	if got := queue.nextRunnableJob(); got != 0 {
		t.Errorf("Expected the restart to run once the album is free, got index %d", got)
	}
}

func TestScannerQueueTakeQueuedJob(t *testing.T) {
	for index := range 3 {
		queue := ScannerQueue{
			up_next: []ScannerJob{makeScannerJob(0), makeScannerJob(1), makeScannerJob(2)},
		}

		if got := queue.takeQueuedJob(index).ctx.GetAlbum().ID; got != index {
			t.Errorf("Expected to take album %d, got %d", index, got)
		}

		left := make([]int, 0, 2)
		for _, job := range queue.up_next {
			left = append(left, job.ctx.GetAlbum().ID)
		}
		want := slices.DeleteFunc([]int{0, 1, 2}, func(id int) bool { return id == index })
		if !slices.Equal(left, want) {
			t.Errorf("Expected %v to stay queued in order, got %v", want, left)
		}
	}
}

func TestScannerQueueProcessQueueAfterCancel(t *testing.T) {
	notifications := make(chan *models.Notification, 10)
	listenerID := notification.RegisterListener(&models.User{}, notifications)
	t.Cleanup(func() { notification.DeregisterListener(listenerID) })

	cancelledJob := makeScannerJob(100)
	queue := ScannerQueue{
		idle_chan:   make(chan bool, 1),
		in_progress: []ScannerJob{cancelledJob},
		settings:    ScannerQueueSettings{max_concurrent_tasks: 2},
	}
	queue.CancelAllJobs()

	// The cancelled job is still finishing its file: the scan is not over.
	throttle := utils.NewThrottle(0)
	queue.processQueue(&throttle)
	if got := <-notifications; got.Header != "Scanning media" {
		t.Errorf("Expected the scan to be reported as running, got %+v", got)
	}

	queue.removeFinishedJob(cancelledJob)
	queue.processQueue(&throttle)
	if got := <-notifications; got.Header != "Scanner stopped" || got.Positive {
		t.Errorf("Expected the scan to be reported as stopped, got %+v", got)
	}
}
