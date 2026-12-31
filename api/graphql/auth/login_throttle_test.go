package auth

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func resetLoginThrottle() {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()
	loginThrottle.byKey = make(map[string]*loginAttempts)
}

func TestLoginThrottle(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	key := "alice\x00192.0.2.1"

	t.Run("first failures are allowed", func(t *testing.T) {
		for i := 0; i < loginFreeFailures-1; i++ {
			assert.True(t, loginAttemptAllowed(key, now))
			recordLoginFailure(key, now)
		}
		assert.True(t, loginAttemptAllowed(key, now))
	})

	t.Run("cooldown starts after the free failures", func(t *testing.T) {
		recordLoginFailure(key, now)
		assert.False(t, loginAttemptAllowed(key, now))
		assert.False(t, loginAttemptAllowed(key, now.Add(loginBaseCooldown-time.Second)))
		assert.True(t, loginAttemptAllowed(key, now.Add(loginBaseCooldown)))
	})

	t.Run("cooldown doubles with further failures", func(t *testing.T) {
		later := now.Add(loginBaseCooldown)
		recordLoginFailure(key, later)
		assert.False(t, loginAttemptAllowed(key, later.Add(2*loginBaseCooldown-time.Second)))
		assert.True(t, loginAttemptAllowed(key, later.Add(2*loginBaseCooldown)))
	})

	t.Run("other usernames and addresses are not affected", func(t *testing.T) {
		assert.True(t, loginAttemptAllowed("bob\x00192.0.2.1", now))
		assert.True(t, loginAttemptAllowed("alice\x00192.0.2.2", now))
	})

	t.Run("old failures stop counting", func(t *testing.T) {
		afterWindow := now.Add(loginFailureWindow + time.Minute)
		assert.True(t, loginAttemptAllowed(key, afterWindow))
		// The record was dropped, so a new failure starts from zero
		// and does not immediately block.
		recordLoginFailure(key, afterWindow)
		assert.True(t, loginAttemptAllowed(key, afterWindow))
	})
}

func TestLoginThrottleSuccessClearsFailures(t *testing.T) {
	resetLoginThrottle()
	ctx := AddClientIPToContext(context.Background(), "192.0.2.1:12345")

	for i := 0; i < loginFreeFailures; i++ {
		RecordLoginFailure(ctx, "Alice")
	}
	// Username matching is case-insensitive.
	assert.False(t, LoginAttemptAllowed(ctx, "alice"))

	RecordLoginSuccess(ctx, "alice")
	assert.True(t, LoginAttemptAllowed(ctx, "Alice"))

	// A different client address has its own record.
	otherCtx := AddClientIPToContext(context.Background(), "192.0.2.2:12345")
	for i := 0; i < loginFreeFailures; i++ {
		RecordLoginFailure(otherCtx, "alice")
	}
	assert.False(t, LoginAttemptAllowed(otherCtx, "alice"))
	assert.True(t, LoginAttemptAllowed(ctx, "alice"))
}
