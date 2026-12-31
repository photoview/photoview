package notification_test

import (
	"context"
	"testing"
	"time"

	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/graphql/notification"
	"github.com/photoview/photoview/api/test_utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	test_utils.UnitTestRun(m)
}

func TestBroadcastSkipsEndedListener(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Nobody reads from this channel, like after a subscription has ended
	ended := notification.RegisterListener(ctx, &models.User{}, make(chan *models.Notification))

	active := make(chan *models.Notification, 1)
	activeID := notification.RegisterListener(t.Context(), &models.User{}, active)

	finished := make(chan error, 1)
	go func() {
		notification.BroadcastNotification(&models.Notification{Key: "test"})
		finished <- notification.DeregisterListener(ended)
	}()

	cancel()

	select {
	case err := <-finished:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("broadcast is blocked by a listener that has ended")
	}

	assert.Equal(t, "test", (<-active).Key)
	assert.NoError(t, notification.DeregisterListener(activeID))
}
