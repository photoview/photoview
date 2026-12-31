package auth

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func resetLoginThrottle() {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()
	loginThrottle.byKey = make(map[string]*loginAttempts)
}

// failAttempt reserves a slot and records a failure, like the
// resolver does for wrong credentials. It reports whether the
// attempt was admitted.
func failAttempt(key string, now time.Time) bool {
	if !beginLoginAttempt(key, now) {
		return false
	}
	recordLoginFailure(key, now)
	return true
}

func TestLoginThrottle(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	key := "alice\x00192.0.2.1"

	t.Run("first failures are allowed", func(t *testing.T) {
		for i := 0; i < loginFreeFailures; i++ {
			assert.True(t, failAttempt(key, now))
		}
	})

	t.Run("cooldown starts after the free failures", func(t *testing.T) {
		assert.False(t, beginLoginAttempt(key, now))
		assert.False(t, beginLoginAttempt(key, now.Add(loginBaseCooldown-time.Second)))
		assert.True(t, beginLoginAttempt(key, now.Add(loginBaseCooldown)))
		releaseLoginAttempt(key)
	})

	t.Run("cooldown doubles with further failures", func(t *testing.T) {
		later := now.Add(loginBaseCooldown)
		assert.True(t, failAttempt(key, later))
		assert.False(t, beginLoginAttempt(key, later.Add(2*loginBaseCooldown-time.Second)))
		assert.True(t, beginLoginAttempt(key, later.Add(2*loginBaseCooldown)))
		releaseLoginAttempt(key)
	})

	t.Run("other usernames and addresses are not affected", func(t *testing.T) {
		assert.True(t, beginLoginAttempt("bob\x00192.0.2.1", now))
		releaseLoginAttempt("bob\x00192.0.2.1")
		assert.True(t, beginLoginAttempt("alice\x00192.0.2.2", now))
		releaseLoginAttempt("alice\x00192.0.2.2")
	})

	t.Run("old failures stop counting", func(t *testing.T) {
		afterWindow := now.Add(loginFailureWindow + time.Minute)
		assert.True(t, failAttempt(key, afterWindow))
		// The old record was dropped, so one new failure does not
		// immediately block.
		assert.True(t, beginLoginAttempt(key, afterWindow))
		releaseLoginAttempt(key)
	})
}

func TestLoginThrottleConcurrentAttempts(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	key := "alice\x00192.0.2.1"

	// Only the free allowance may be in flight at once; the rest
	// are refused before any failure is recorded.
	for i := 0; i < loginFreeFailures; i++ {
		assert.True(t, beginLoginAttempt(key, now))
	}
	assert.False(t, beginLoginAttempt(key, now))

	// Settling the in-flight attempts as failures arms the cooldown.
	for i := 0; i < loginFreeFailures; i++ {
		recordLoginFailure(key, now)
	}
	assert.False(t, beginLoginAttempt(key, now))

	// After the cooldown, one probe attempt at a time.
	later := now.Add(loginBaseCooldown)
	assert.True(t, beginLoginAttempt(key, later))
	assert.False(t, beginLoginAttempt(key, later))
	releaseLoginAttempt(key)
	assert.True(t, beginLoginAttempt(key, later))
	releaseLoginAttempt(key)
}

func TestLoginThrottleSuccessClearsFailures(t *testing.T) {
	resetLoginThrottle()
	ctx := AddClientIPToContext(context.Background(), "192.0.2.1:12345")

	for i := 0; i < loginFreeFailures; i++ {
		assert.True(t, BeginLoginAttempt(ctx, "Alice"))
		RecordLoginFailure(ctx, "Alice")
	}
	// Username matching is case-insensitive and ignores trailing
	// spaces, matching how the database finds the account.
	assert.False(t, BeginLoginAttempt(ctx, "alice"))
	assert.False(t, BeginLoginAttempt(ctx, "alice "))

	RecordLoginSuccess(ctx, "alice")
	assert.True(t, BeginLoginAttempt(ctx, "Alice"))
	ReleaseLoginAttempt(ctx, "Alice")

	// A different client address has its own record.
	otherCtx := AddClientIPToContext(context.Background(), "192.0.2.2:12345")
	for i := 0; i < loginFreeFailures; i++ {
		assert.True(t, BeginLoginAttempt(otherCtx, "alice"))
		RecordLoginFailure(otherCtx, "alice")
	}
	assert.False(t, BeginLoginAttempt(otherCtx, "alice"))
	assert.True(t, BeginLoginAttempt(ctx, "alice"))
	ReleaseLoginAttempt(ctx, "alice")
}

func TestLoginThrottleTrackedPairsAreCapped(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// Far more distinct pairs than the cap, including very long
	// usernames; the map must stay bounded either way.
	for i := 0; i < loginMaxTracked+2000; i++ {
		key := loginThrottleKey(context.Background(),
			fmt.Sprintf("user-%d-%s", i, strings.Repeat("x", 500)))
		assert.True(t, failAttempt(key, now.Add(time.Duration(i)*time.Second)))
	}

	loginThrottle.Lock()
	tracked := len(loginThrottle.byKey)
	loginThrottle.Unlock()
	assert.LessOrEqual(t, tracked, loginMaxTracked)
}
