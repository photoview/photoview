package notification

import (
	"testing"
	"time"

	"github.com/photoview/photoview/api/graphql/models"
)

// A listener whose client stops reading leaves its one-message channel full.
// A broadcast must not wait on it: the scanner broadcasts from its queue, and
// one waiting broadcast stopped every scan that came after it, for every user,
// until the connection ended (#1563).
func TestBroadcastNotificationDoesNotWaitOnAFullListener(t *testing.T) {
	prevListeners, prevID := notificationListeners, nextNotificationId
	t.Cleanup(func() { notificationListeners, nextNotificationId = prevListeners, prevID })

	full := make(chan *models.Notification, 1)
	full <- &models.Notification{Key: "fills the buffer"}
	RegisterListener(&models.User{}, full)

	reading := make(chan *models.Notification, 1)
	RegisterListener(&models.User{}, reading)

	done := make(chan struct{})
	go func() {
		BroadcastNotification(&models.Notification{Key: "scan finished"})
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("BroadcastNotification is still waiting on a listener that does not read")
	}

	select {
	case got := <-reading:
		if got.Key != "scan finished" {
			t.Errorf("the reading listener got %q, want the new notification", got.Key)
		}
	default:
		t.Error("the listener that reads was not sent the notification")
	}
}

// A progress update waiting in the buffer makes way for the message that ends
// it: the completion carries the timeout the client clears the notification
// with, and without it the album would stay on screen as still processing.
func TestBroadcastNotificationKeepsATerminalUpdateOverAQueuedProgress(t *testing.T) {
	prevListeners, prevID := notificationListeners, nextNotificationId
	t.Cleanup(func() { notificationListeners, nextNotificationId = prevListeners, prevID })

	buffered := make(chan *models.Notification, 1)
	buffered <- &models.Notification{Key: "album", Type: models.NotificationTypeProgress}
	RegisterListener(&models.User{}, buffered)

	timeout := 2000
	done := &models.Notification{Key: "album", Type: models.NotificationTypeMessage, Timeout: &timeout}

	finished := make(chan struct{})
	go func() {
		BroadcastNotification(done)
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("BroadcastNotification is still waiting on the full listener")
	}

	select {
	case got := <-buffered:
		if got != done {
			t.Fatalf("the listener holds %+v, want the completion", got)
		}
	default:
		t.Fatal("the completion was dropped")
	}
}

// A second progress update for a listener that is not reading is dropped: the
// buffered one is still the latest, and the completion behind it replaces it.
func TestBroadcastNotificationDropsAProgressUpdateWhenTheBufferIsFull(t *testing.T) {
	prevListeners, prevID := notificationListeners, nextNotificationId
	t.Cleanup(func() { notificationListeners, nextNotificationId = prevListeners, prevID })

	buffered := make(chan *models.Notification, 1)
	first := &models.Notification{Key: "album", Type: models.NotificationTypeProgress}
	buffered <- first
	RegisterListener(&models.User{}, buffered)

	BroadcastNotification(&models.Notification{Key: "album", Type: models.NotificationTypeProgress})

	select {
	case got := <-buffered:
		if got != first {
			t.Fatalf("the listener holds %+v, want the buffered progress update", got)
		}
	default:
		t.Fatal("the buffered progress update was lost")
	}
}
