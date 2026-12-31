package notification

import (
	"testing"
	"time"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/stretchr/testify/require"
)

func TestBroadcastNotificationSkipsFullListener(t *testing.T) {
	user := &models.User{}
	slow := make(chan *models.Notification, 1)
	ready := make(chan *models.Notification, 1)
	for _, ch := range []NotificationChannel{slow, ready} {
		id := RegisterListener(user, ch)
		t.Cleanup(func() { require.NoError(t, DeregisterListener(id)) })
	}

	queued := &models.Notification{Key: "queued"}
	slow <- queued

	update := &models.Notification{Key: "update"}
	done := make(chan struct{})
	go func() {
		BroadcastNotification(update)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		<-slow // Unblock the sender so cleanup can acquire the lock.
		t.Fatal("broadcast blocked on a full listener")
	}

	require.Len(t, ready, 1)
	require.Same(t, update, <-ready)
	require.Len(t, slow, 1)
	require.Same(t, queued, <-slow)

	next := &models.Notification{Key: "next"}
	BroadcastNotification(next)
	require.Len(t, slow, 1)
	require.Same(t, next, <-slow)
}
