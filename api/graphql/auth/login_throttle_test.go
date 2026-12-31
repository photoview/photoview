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

	alice := UnknownLoginIdentity("Alice")
	for i := 0; i < loginFreeFailures; i++ {
		assert.True(t, BeginLoginAttempt(ctx, alice))
		RecordLoginFailure(ctx, alice)
	}
	// Unknown usernames are matched case-insensitively and ignore
	// trailing spaces, so variants share one record.
	assert.False(t, BeginLoginAttempt(ctx, UnknownLoginIdentity("alice")))
	assert.False(t, BeginLoginAttempt(ctx, UnknownLoginIdentity("alice ")))

	RecordLoginSuccess(ctx, UnknownLoginIdentity("alice"))
	assert.True(t, BeginLoginAttempt(ctx, alice))
	ReleaseLoginAttempt(ctx, alice)

	// A different client address has its own record.
	otherCtx := AddClientIPToContext(context.Background(), "192.0.2.2:12345")
	for i := 0; i < loginFreeFailures; i++ {
		assert.True(t, BeginLoginAttempt(otherCtx, alice))
		RecordLoginFailure(otherCtx, alice)
	}
	assert.False(t, BeginLoginAttempt(otherCtx, alice))
	assert.True(t, BeginLoginAttempt(ctx, alice))
	ReleaseLoginAttempt(ctx, alice)
}

func TestLoginThrottleCaseVariantAccountsStaySeparate(t *testing.T) {
	resetLoginThrottle()
	ctx := AddClientIPToContext(context.Background(), "192.0.2.1:12345")

	// "Alice" and "alice" can be separate accounts on a
	// case-sensitive database, so they are throttled by user ID.
	upper, lower := UserLoginIdentity(1), UserLoginIdentity(2)
	for i := 0; i < loginFreeFailures; i++ {
		assert.True(t, BeginLoginAttempt(ctx, upper))
		RecordLoginFailure(ctx, upper)
	}
	assert.False(t, BeginLoginAttempt(ctx, upper))

	// Signing in to the other account must not clear the first
	// account's failures or its cooldown.
	assert.True(t, BeginLoginAttempt(ctx, lower))
	RecordLoginSuccess(ctx, lower)
	assert.False(t, BeginLoginAttempt(ctx, upper))

	// An unknown username cannot collide with an account identity.
	assert.NotEqual(t, UnknownLoginIdentity("user:1"), UserLoginIdentity(1))
}

func TestLoginThrottleTrackedPairsAreCapped(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// Far more distinct pairs than the cap, including very long
	// usernames; the map must stay bounded either way. All attempts
	// share one timestamp so the records stay inside the failure
	// window and only capacity eviction can bound the map.
	for i := 0; i < loginMaxTracked+2000; i++ {
		key := loginThrottleKey(context.Background(),
			fmt.Sprintf("user-%d-%s", i, strings.Repeat("x", 500)))
		assert.True(t, failAttempt(key, now))
	}

	loginThrottle.Lock()
	tracked := len(loginThrottle.byKey)
	loginThrottle.Unlock()
	assert.LessOrEqual(t, tracked, loginMaxTracked)
}

func TestLoginThrottleSuccessKeepsOtherReservations(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	key := "alice\x00192.0.2.1"

	// Two attempts in flight; one succeeds.
	assert.True(t, beginLoginAttempt(key, now))
	assert.True(t, beginLoginAttempt(key, now))
	recordLoginSuccess(key)

	// The other reservation still counts, so only the remaining
	// free allowance may start.
	for i := 0; i < loginFreeFailures-1; i++ {
		assert.True(t, beginLoginAttempt(key, now))
	}
	assert.False(t, beginLoginAttempt(key, now))
}

func TestLoginThrottleCooldownSurvivesUsernameFlood(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	key := "alice\x00192.0.2.1"

	for i := 0; i < loginFreeFailures; i++ {
		assert.True(t, failAttempt(key, now))
	}
	assert.False(t, beginLoginAttempt(key, now))

	// A flood of distinct single-failure usernames past the cap,
	// all inside the cooldown, must not evict the throttled pair.
	for i := 0; i < loginMaxTracked+2000; i++ {
		floodKey := fmt.Sprintf("flood-%d\x00192.0.2.1", i)
		assert.True(t, failAttempt(floodKey, now))
	}
	assert.False(t, beginLoginAttempt(key, now))
}

func TestLoginThrottleCapRefusesWhenAllInFlight(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	for i := 0; i < loginMaxTracked; i++ {
		assert.True(t, beginLoginAttempt(fmt.Sprintf("user-%d", i), now))
	}
	// Nothing can be evicted, so a new pair is refused rather
	// than admitted against a record pruning would remove.
	assert.False(t, beginLoginAttempt("one-too-many", now))

	loginThrottle.Lock()
	tracked := len(loginThrottle.byKey)
	loginThrottle.Unlock()
	assert.Equal(t, loginMaxTracked, tracked)

	// Once a slot settles, new pairs are admitted again.
	releaseLoginAttempt("user-0")
	assert.True(t, beginLoginAttempt("one-too-many", now))
}

func TestLoginThrottleCapRefusesWhenAllInCooldown(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// Saturate the cap with pairs whose cooldown is still running.
	for i := 0; i < loginMaxTracked; i++ {
		key := fmt.Sprintf("user-%d", i)
		for j := 0; j < loginFreeFailures; j++ {
			assert.True(t, failAttempt(key, now))
		}
	}

	// No record may be evicted to make room, so a new pair is
	// refused and every active cooldown stays intact.
	assert.False(t, beginLoginAttempt("one-too-many", now))

	loginThrottle.Lock()
	tracked := len(loginThrottle.byKey)
	loginThrottle.Unlock()
	assert.Equal(t, loginMaxTracked, tracked)
	assert.False(t, beginLoginAttempt("user-0", now))
	assert.False(t, beginLoginAttempt(fmt.Sprintf("user-%d", loginMaxTracked-1), now))

	// Once the cooldowns expire, their records can be evicted and
	// new pairs are admitted again.
	later := now.Add(loginBaseCooldown)
	assert.True(t, beginLoginAttempt("one-too-many", later))
	releaseLoginAttempt("one-too-many")

	loginThrottle.Lock()
	tracked = len(loginThrottle.byKey)
	loginThrottle.Unlock()
	assert.LessOrEqual(t, tracked, loginMaxTracked)
}

func TestLoginThrottleUnknownFloodCannotBlockAccounts(t *testing.T) {
	resetLoginThrottle()
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

	// Fill the unknown-username pool with pairs in an active
	// cooldown, the cheapest flood there is: invented usernames
	// never reach the password check.
	for i := 0; i < loginMaxTrackedUnknown; i++ {
		key := loginThrottleKey(context.Background(),
			UnknownLoginIdentity(fmt.Sprintf("made-up-%d", i)))
		for j := 0; j < loginFreeFailures; j++ {
			assert.True(t, failAttempt(key, now))
		}
	}

	// A further unknown username is refused, but an existing
	// account's first attempt is still admitted.
	unknownKey := loginThrottleKey(context.Background(),
		UnknownLoginIdentity("one-more-made-up"))
	assert.False(t, beginLoginAttempt(unknownKey, now))
	accountKey := loginThrottleKey(context.Background(), UserLoginIdentity(1))
	assert.True(t, beginLoginAttempt(accountKey, now))
	releaseLoginAttempt(accountKey)
}
