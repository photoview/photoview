package auth

import (
	"context"
	"net"
	"strings"
	"sync"
	"time"
)

// Sign-in throttling.
//
// Failed sign-in attempts are counted per username and client address.
// After a few failures in a row, further attempts for that pair are
// refused for a cooldown that doubles with every additional failure,
// so guessing a password quickly becomes impractical while a user who
// mistyped their password a few times is only delayed briefly.
// A successful sign-in clears the record.
//
// The state is kept in memory: restarting the server resets it, which
// is acceptable for a throttle and avoids writing to the database on
// every failed attempt.

const (
	// Number of consecutive failures allowed before a cooldown applies.
	loginFreeFailures = 5
	// Cooldown after the first failure beyond the free allowance;
	// it doubles with each further failure up to loginMaxCooldown.
	loginBaseCooldown = 5 * time.Second
	loginMaxCooldown  = 5 * time.Minute
	// Failures older than this no longer count towards the throttle.
	loginFailureWindow = 15 * time.Minute
	// Above this many tracked pairs, expired records are pruned so
	// that attempts with many different usernames cannot grow the
	// map without bound.
	loginMaxTracked = 10000
)

type loginAttempts struct {
	failures     int
	lastFailure  time.Time
	blockedUntil time.Time
}

var loginThrottle = struct {
	sync.Mutex
	byKey map[string]*loginAttempts
}{byKey: make(map[string]*loginAttempts)}

var clientIPCtxKey = &contextKey{"clientIP"}

// AddClientIPToContext stores the client address of an HTTP request in
// the context, so sign-in attempts can be throttled per client.
func AddClientIPToContext(ctx context.Context, remoteAddr string) context.Context {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	return context.WithValue(ctx, clientIPCtxKey, host)
}

func loginThrottleKey(ctx context.Context, username string) string {
	clientIP, _ := ctx.Value(clientIPCtxKey).(string)
	return strings.ToLower(username) + "\x00" + clientIP
}

// LoginAttemptAllowed reports whether a sign-in attempt for the given
// username may proceed, or is still in a cooldown after repeated
// failures.
func LoginAttemptAllowed(ctx context.Context, username string) bool {
	return loginAttemptAllowed(loginThrottleKey(ctx, username), time.Now())
}

// RecordLoginFailure counts a failed sign-in attempt and starts or
// extends the cooldown once the free allowance is used up.
func RecordLoginFailure(ctx context.Context, username string) {
	recordLoginFailure(loginThrottleKey(ctx, username), time.Now())
}

// RecordLoginSuccess clears the failure record after a successful
// sign-in.
func RecordLoginSuccess(ctx context.Context, username string) {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()
	delete(loginThrottle.byKey, loginThrottleKey(ctx, username))
}

func loginAttemptAllowed(key string, now time.Time) bool {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	attempts, ok := loginThrottle.byKey[key]
	if !ok {
		return true
	}
	if now.Sub(attempts.lastFailure) > loginFailureWindow {
		delete(loginThrottle.byKey, key)
		return true
	}
	return !now.Before(attempts.blockedUntil)
}

func recordLoginFailure(key string, now time.Time) {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	if len(loginThrottle.byKey) > loginMaxTracked {
		for trackedKey, attempts := range loginThrottle.byKey {
			if now.Sub(attempts.lastFailure) > loginFailureWindow {
				delete(loginThrottle.byKey, trackedKey)
			}
		}
	}

	attempts, ok := loginThrottle.byKey[key]
	if !ok || now.Sub(attempts.lastFailure) > loginFailureWindow {
		attempts = &loginAttempts{}
		loginThrottle.byKey[key] = attempts
	}

	attempts.failures++
	attempts.lastFailure = now

	if attempts.failures >= loginFreeFailures {
		cooldown := loginBaseCooldown << (attempts.failures - loginFreeFailures)
		if cooldown > loginMaxCooldown || cooldown <= 0 {
			cooldown = loginMaxCooldown
		}
		attempts.blockedUntil = now.Add(cooldown)
	}
}
