package notification

import (
	"errors"
	"log"
	"sync"

	"github.com/photoview/photoview/api/graphql/models"
)

// NotificationChannel carries notifications to one listener. It is not
// send-only: when a listener's buffer is full, the broadcaster reads the
// message waiting there to make room for a terminal update.
type NotificationChannel = chan *models.Notification

type NotificationListener struct {
	listenerID int
	user       models.User
	channel    NotificationChannel
}

func NewListener(user models.User, channel NotificationChannel) *NotificationListener {
	nextNotificationId++
	return &NotificationListener{
		listenerID: nextNotificationId,
		user:       user,
		channel:    channel,
	}
}

var notificationListeners []*NotificationListener = make([]*NotificationListener, 0)
var nextNotificationId = 0
var notificationLock = &sync.Mutex{}

func RegisterListener(user *models.User, channel NotificationChannel) int {
	log.Println("Registering notification listener")

	notificationLock.Lock()
	defer notificationLock.Unlock()

	notificationListeners = append(notificationListeners, NewListener(*user, channel))
	return nextNotificationId
}

func DeregisterListener(listenerID int) error {

	notificationLock.Lock()
	defer notificationLock.Unlock()

	for i, listener := range notificationListeners {

		log.Println("Deregistering notification listener")

		if listener.listenerID == listenerID {

			if len(notificationListeners) > 1 {
				lastIndex := len(notificationListeners) - 1
				lastListener := notificationListeners[lastIndex]
				notificationListeners[i] = lastListener
				notificationListeners[lastIndex] = nil
				notificationListeners = notificationListeners[:lastIndex]
			} else {
				notificationListeners = make([]*NotificationListener, 0)
			}

			return nil
		}
	}

	return errors.New("ListenerID not found, while trying to deregister it")
}

// offer hands the notification to one listener without waiting. When the
// listener's buffer is full, a notification that carries a timeout is the end
// of the progress update it replaces (album processing done) and clears itself
// on the client, so the buffered message makes way for it instead of the
// terminal update being lost; any other notification is dropped, so a slow
// connection cannot hold up the scan.
func offer(listener *NotificationListener, notification *models.Notification) {
	select {
	case listener.channel <- notification:
		return
	default:
	}

	if notification.Timeout == nil {
		return
	}

	select {
	case <-listener.channel:
	default:
	}

	select {
	case listener.channel <- notification:
	default:
	}
}

func BroadcastNotification(notification *models.Notification) {

	if notification == nil {
		return
	}

	// The listeners are copied and the lock released before anything is sent.
	// A listener whose client stopped reading leaves its one-message channel
	// full, and waiting on it with the lock held kept DeregisterListener from
	// removing it, which stopped every scan that broadcast afterwards (#1563).
	notificationLock.Lock()
	listeners := make([]*NotificationListener, len(notificationListeners))
	copy(listeners, notificationListeners)
	notificationLock.Unlock()

	for _, listener := range listeners {
		offer(listener, notification)
	}

}
