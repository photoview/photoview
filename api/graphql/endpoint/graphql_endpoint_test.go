package graphql_endpoint_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/photoview/photoview/api/dataloader"
	"github.com/photoview/photoview/api/graphql/auth"
	graphql_endpoint "github.com/photoview/photoview/api/graphql/endpoint"
	"github.com/photoview/photoview/api/graphql/models"
	"github.com/photoview/photoview/api/graphql/notification"
	"github.com/photoview/photoview/api/test_utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	test_utils.UnitTestRun(m)
}

func TestGraphqlEndpoint(t *testing.T) {
	db := test_utils.DatabaseTest(t)

	t.Run("creates server successfully", func(t *testing.T) {
		server := graphql_endpoint.GraphqlEndpoint(db)
		assert.NotNil(t, server)
	})
}

func TestWebsocketTokenRevoked(t *testing.T) {
	t.Setenv("PHOTOVIEW_DEVELOPMENT_MODE", "1")
	db := test_utils.DatabaseTest(t)

	password := "test_password"
	user, err := models.RegisterUser(db, "testuser", &password, false)
	require.NoError(t, err)

	handler := dataloader.Middleware(db)(auth.Middleware(db)(graphql_endpoint.GraphqlEndpoint(db)))
	server := httptest.NewServer(handler)
	defer server.Close()

	type message = map[string]any

	// connect returns functions to send a message and to read the next one
	connect := func(t *testing.T, token string) (func(message), func() message) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		t.Cleanup(cancel)

		conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"),
			&coderws.DialOptions{Subprotocols: []string{"graphql-transport-ws"}})
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.CloseNow() })

		send := func(msg message) {
			require.NoError(t, wsjson.Write(ctx, conn, msg))
		}
		read := func() message {
			for {
				var msg message
				require.NoError(t, wsjson.Read(ctx, conn, &msg))
				if msg["type"] != "ping" && msg["type"] != "pong" {
					return msg
				}
			}
		}

		send(message{"type": "connection_init", "payload": message{"Authorization": "Bearer " + token}})
		require.Equal(t, "connection_ack", read()["type"])

		return send, read
	}

	revoke := func(t *testing.T, token string) {
		require.NoError(t, db.Where("value = ?", token).Delete(&models.AccessToken{}).Error)
	}

	const query = "query { myUser { username } }"
	const subscription = "subscription { notification { key } }"

	t.Run("new operation", func(t *testing.T) {
		token, err := user.GenerateAccessToken(db)
		require.NoError(t, err)
		send, read := connect(t, token.Value)

		send(message{"id": "1", "type": "subscribe", "payload": message{"query": query}})
		require.Equal(t, message{"myUser": message{"username": "testuser"}}, read()["payload"].(message)["data"])
		require.Equal(t, "complete", read()["type"])

		revoke(t, token.Value)

		send(message{"id": "2", "type": "subscribe", "payload": message{"query": query}})
		payload := read()["payload"].(message)
		require.Nil(t, payload["data"])
		assert.Contains(t, payload["errors"].([]any)[0].(message)["message"], auth.INVALID_AUTH_TOKEN)
		assert.Equal(t, "complete", read()["type"])
	})

	t.Run("active subscription", func(t *testing.T) {
		token, err := user.GenerateAccessToken(db)
		require.NoError(t, err)
		send, read := connect(t, token.Value)

		// Broadcast until the event arrives, since the listener is registered asynchronously
		broadcast := func() func() {
			stop := make(chan struct{})
			go func() {
				for {
					select {
					case <-stop:
						return
					case <-time.After(20 * time.Millisecond):
						notification.BroadcastNotification(&models.Notification{Key: "test"})
					}
				}
			}()
			return func() { close(stop) }
		}

		send(message{"id": "1", "type": "subscribe", "payload": message{"query": subscription}})
		stop := broadcast()
		defer stop()
		require.Equal(t, message{"notification": message{"key": "test"}}, read()["payload"].(message)["data"])

		revoke(t, token.Value)

		// Events sent before the token was deleted may still be queued
		for range 20 {
			msg := read()
			if payload, ok := msg["payload"].(message); ok && payload["errors"] != nil {
				assert.Nil(t, payload["data"])
				assert.Contains(t, payload["errors"].([]any)[0].(message)["message"], auth.INVALID_AUTH_TOKEN)
				assert.Equal(t, "complete", read()["type"])
				return
			}
			require.Equal(t, "next", msg["type"])
		}
		t.Fatal("subscription kept receiving events")
	})
}
