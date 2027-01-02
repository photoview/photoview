package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"sort"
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
// Attempts reserve a slot before the password is checked, so a burst
// of concurrent guesses cannot all slip in before the first failure
// is recorded. Every reservation must be settled by recording a
// failure, a success, or releasing it when the attempt could not be
// checked at all.
//
// The state is kept in memory: restarting the server resets it, which
// is acceptable for a throttle and avoids writing to the database on
// every failed attempt. The number of tracked pairs is capped; when
// the cap is reached the records with the fewest failures are
// dropped first. A record with an attempt in flight or a cooldown
// still running is never dropped, so a flood of new usernames
// cannot evict a pair that is in cooldown. If every tracked pair is
// protected that way, attempts for new pairs are refused until some
// cooldowns expire instead of evicting an active one.
//
// Existing accounts and unknown usernames have separate caps, the
// unknown one much smaller. Made-up usernames are cheap to invent,
// so without that split one client could fill the whole map with
// cooling-down unknown names and get real accounts refused before
// their password is even checked. Filling the unknown pool only
// refuses further unknown names.

const (
	// Number of consecutive failures allowed before a cooldown applies.
	loginFreeFailures = 5
	// Cooldown after the first failure beyond the free allowance;
	// it doubles with each further failure up to loginMaxCooldown.
	loginBaseCooldown = 5 * time.Second
	loginMaxCooldown  = 5 * time.Minute
	// Failures older than this no longer count towards the throttle.
	loginFailureWindow = 15 * time.Minute
	// Hard cap on tracked account/address pairs.
	loginMaxTracked = 10000
	// Hard cap on tracked unknown-username/address pairs, kept
	// separate and smaller so invented usernames cannot use up
	// the capacity real accounts need.
	loginMaxTrackedUnknown = 2000
)

type loginAttempts struct {
	failures     int
	inFlight     int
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

// UserLoginIdentity identifies an existing account for throttling.
// The user ID follows the database's own matching rules: spellings
// that resolve to the same account share one record, while accounts
// whose names differ only by case or trailing spaces (separate
// accounts on a case-sensitive database) keep separate records, so
// a success on one cannot clear the failures recorded for the other.
func UserLoginIdentity(userID int) string {
	return fmt.Sprintf("user:%d", userID)
}

// UnknownLoginIdentity identifies a submitted username that matches
// no account. It is canonicalised so case and trailing-space
// variants share one record, and prefixed so it can never collide
// with an existing account's identity.
func UnknownLoginIdentity(username string) string {
	return "name:" + strings.ToLower(strings.TrimRight(username, " "))
}

func loginThrottleKey(ctx context.Context, identity string) string {
	clientIP, _ := ctx.Value(clientIPCtxKey).(string)
	// Hashing bounds the key size no matter how long the submitted
	// username is. The prefix keeps the pool (existing account or
	// unknown username) readable from the key, so the two caps can
	// be enforced separately.
	sum := sha256.Sum256([]byte(identity + "\x00" + clientIP))
	if strings.HasPrefix(identity, "name:") {
		return "n:" + hex.EncodeToString(sum[:])
	}
	return "u:" + hex.EncodeToString(sum[:])
}

// loginPoolCap returns the cap for the pool a key belongs to.
// Unknown usernames (keys from UnknownLoginIdentity) get the
// smaller pool; everything else is an existing account.
func loginPoolCap(key string) (unknown bool, cap int) {
	if strings.HasPrefix(key, "n:") {
		return true, loginMaxTrackedUnknown
	}
	return false, loginMaxTracked
}

// loginPoolCount counts tracked pairs in one pool. Callers must
// hold the lock.
func loginPoolCount(unknown bool) int {
	count := 0
	for trackedKey := range loginThrottle.byKey {
		if strings.HasPrefix(trackedKey, "n:") == unknown {
			count++
		}
	}
	return count
}

// BeginLoginAttempt reserves a slot for a sign-in attempt and reports
// whether it may proceed. It returns false while the pair is in a
// cooldown, and also when enough attempts are already in flight that
// admitting another would exceed the free allowance. A reserved slot
// must be settled with RecordLoginFailure, RecordLoginSuccess or
// ReleaseLoginAttempt.
func BeginLoginAttempt(ctx context.Context, identity string) bool {
	return beginLoginAttempt(loginThrottleKey(ctx, identity), time.Now())
}

// ReleaseLoginAttempt gives back a reserved slot without counting a
// failure, for attempts that could not be checked (for example a
// database error rather than wrong credentials).
func ReleaseLoginAttempt(ctx context.Context, identity string) {
	releaseLoginAttempt(loginThrottleKey(ctx, identity))
}

// RecordLoginFailure counts a failed sign-in attempt and starts or
// extends the cooldown once the free allowance is used up.
func RecordLoginFailure(ctx context.Context, identity string) {
	recordLoginFailure(loginThrottleKey(ctx, identity), time.Now())
}

// RecordLoginSuccess clears the failure record after a successful
// sign-in.
func RecordLoginSuccess(ctx context.Context, identity string) {
	recordLoginSuccess(loginThrottleKey(ctx, identity))
}

func recordLoginSuccess(key string) {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	attempts, ok := loginThrottle.byKey[key]
	if !ok {
		return
	}
	// Settle only this attempt's reservation. Other attempts for
	// the same pair may still be in flight, and their reservations
	// must keep counting until they settle themselves.
	if attempts.inFlight > 0 {
		attempts.inFlight--
	}
	if attempts.inFlight == 0 {
		delete(loginThrottle.byKey, key)
		return
	}
	attempts.failures = 0
	attempts.blockedUntil = time.Time{}
}

func beginLoginAttempt(key string, now time.Time) bool {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	attempts, ok := loginThrottle.byKey[key]
	if ok && attempts.inFlight == 0 && now.Sub(attempts.lastFailure) > loginFailureWindow {
		delete(loginThrottle.byKey, key)
		ok = false
	}
	created := false
	if !ok {
		attempts = &loginAttempts{lastFailure: now}
		loginThrottle.byKey[key] = attempts
		created = true
	}

	if now.Before(attempts.blockedUntil) {
		return false
	}
	if attempts.failures >= loginFreeFailures {
		// The cooldown has expired: let one attempt through at a
		// time until it succeeds or fails and re-arms the cooldown.
		if attempts.inFlight > 0 {
			return false
		}
	} else if attempts.failures+attempts.inFlight >= loginFreeFailures {
		return false
	}

	// Reserve the slot before pruning, so the new record is not
	// itself an eviction candidate. If every other record is
	// protected (in flight or in an active cooldown) and the cap
	// still cannot be met, refuse the attempt rather than evicting
	// an active cooldown or admitting it against a detached record.
	attempts.inFlight++
	if created {
		unknown, cap := loginPoolCap(key)
		pruneLoginThrottleLocked(now, unknown)
		if len(loginThrottle.byKey) > cap && loginPoolCount(unknown) > cap {
			delete(loginThrottle.byKey, key)
			return false
		}
	}
	return true
}

func releaseLoginAttempt(key string) {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	if attempts, ok := loginThrottle.byKey[key]; ok && attempts.inFlight > 0 {
		attempts.inFlight--
	}
}

func recordLoginFailure(key string, now time.Time) {
	loginThrottle.Lock()
	defer loginThrottle.Unlock()

	attempts, ok := loginThrottle.byKey[key]
	created := false
	if !ok || (attempts.inFlight == 0 && now.Sub(attempts.lastFailure) > loginFailureWindow) {
		attempts = &loginAttempts{}
		loginThrottle.byKey[key] = attempts
		created = true
	}
	if attempts.inFlight > 0 {
		attempts.inFlight--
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
	if created {
		unknown, _ := loginPoolCap(key)
		pruneLoginThrottleLocked(now, unknown)
	}
}

// pruneLoginThrottleLocked enforces one pool's cap on tracked
// pairs. Expired records go first; if that is not enough, records
// with the fewest failures (oldest first among equals) are dropped
// in a batch so this does not run on every new pair. Evicting
// fewest-failure records first means a flood of single-failure
// usernames cannot push out a pair that is in cooldown. Only
// records in the same pool are counted or dropped, so a flood of
// unknown usernames never evicts or blocks an existing account.
//
// A record is protected, and never evicted, while an attempt for it
// is in flight or its cooldown is still running. If no safe
// evictions remain the pool is left over its cap: beginLoginAttempt
// then refuses the new pair, and a failure recorded without a
// reservation is kept until protected records expire, since
// dropping an active cooldown would reopen guessing against it.
// Callers must hold the lock.
func pruneLoginThrottleLocked(now time.Time, unknown bool) {
	cap := loginMaxTracked
	if unknown {
		cap = loginMaxTrackedUnknown
	}
	if len(loginThrottle.byKey) <= cap || loginPoolCount(unknown) <= cap {
		return
	}
	for trackedKey, attempts := range loginThrottle.byKey {
		if strings.HasPrefix(trackedKey, "n:") != unknown {
			continue
		}
		if attempts.inFlight == 0 && !now.Before(attempts.blockedUntil) &&
			now.Sub(attempts.lastFailure) > loginFailureWindow {
			delete(loginThrottle.byKey, trackedKey)
		}
	}
	poolCount := loginPoolCount(unknown)
	if poolCount <= cap {
		return
	}

	type entry struct {
		key         string
		failures    int
		lastFailure time.Time
	}
	entries := make([]entry, 0, poolCount)
	for trackedKey, attempts := range loginThrottle.byKey {
		if strings.HasPrefix(trackedKey, "n:") != unknown {
			continue
		}
		if attempts.inFlight == 0 && !now.Before(attempts.blockedUntil) {
			entries = append(entries, entry{trackedKey, attempts.failures, attempts.lastFailure})
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].failures != entries[j].failures {
			return entries[i].failures < entries[j].failures
		}
		return entries[i].lastFailure.Before(entries[j].lastFailure)
	})
	target := cap - cap/10
	for _, e := range entries {
		if poolCount <= target {
			break
		}
		delete(loginThrottle.byKey, e.key)
		poolCount--
	}
}
