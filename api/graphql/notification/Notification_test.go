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
