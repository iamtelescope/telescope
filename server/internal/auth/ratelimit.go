package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/response"
)

type limitRule struct {
	name   string
	max    int
	window time.Duration
}

var (
	limitByUserAddr = limitRule{name: "user_addr", max: 10, window: 15 * time.Minute}
	limitByUser     = limitRule{name: "user", max: 100, window: 15 * time.Minute}
	limitByAddr     = limitRule{name: "addr", max: 300, window: 15 * time.Minute}
)

const attemptRetention = 24 * time.Hour

const (
	attemptChargedKey = "auth.attempt.charged"

	// The key whose counter was cleared outright, so that nothing tries to
	// hand a slot back to a counter that no longer holds it.
	attemptSettledKey = "auth.attempt.settled"
)

// What an attempt took, and where. A refund names the slot rather than the key
// alone: the counter is a sum, so subtracting from the wrong window takes the
// slot away from whoever reserved it there.
type attemptSlot struct {
	key         string
	windowStart time.Time
}

func userAttemptKey(username string) string { return "user:" + username }

func addrDigest(key []byte, addr string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(addr))
	return hex.EncodeToString(mac.Sum(nil))
}

func AddrAttemptKey(key []byte, addr string) string {
	return "addr:" + addrDigest(key, addr)
}

func UserAddrAttemptKey(key []byte, username, addr string) string {
	return "useraddr:" + addrDigest(key, addr) + ":" + username
}

func (h *Handler) addrAttemptKey(addr string) string {
	return AddrAttemptKey(h.limiterKey, addr)
}

func (h *Handler) userAddrAttemptKey(username, addr string) string {
	return UserAddrAttemptKey(h.limiterKey, username, addr)
}

func (h *Handler) SetLimiterKey(key []byte) {
	h.limiterKey = key
}

// Only failures are counted. Charging every attempt made the allowance
// something ordinary use consumed -- everyone behind one NAT shares an
// address bucket, and a busy morning would spend it without a single bad
// password being tried. Counting failures leaves the ceiling where the abuse
// is, and a caller who keeps succeeding never approaches it.
//
// The attempt is taken here rather than counted after the password check.
// Reading the counter on the way in and writing it on the way out left every
// request in flight invisible to the ones beside it: a burst all read the
// same value, all passed, and the ceiling only met whatever arrived after the
// first of them had finished. An attempt that turns out not to have spent a
// credential gives its slot back, which is what keeps ordinary use, malformed
// input and an outage out of the counters.
func (h *Handler) admitAttempt(c *gin.Context, username string) (func(), bool) {
	ctx := c.Request.Context()
	addr := c.ClientIP()

	addrSlot, ok := h.takeAttempt(ctx, c, h.addrAttemptKey(addr), limitByAddr, username, addr)
	if !ok {
		return nil, false
	}
	taken := []attemptSlot{addrSlot}

	if username != "" {
		for _, b := range []struct {
			key  string
			rule limitRule
		}{
			{h.userAddrAttemptKey(username, addr), limitByUserAddr},
			{userAttemptKey(username), limitByUser},
		} {
			slot, ok := h.takeAttempt(ctx, c, b.key, b.rule, username, addr)
			if !ok {
				// A username that is already locked out must not spend the
				// address allowance too, or one throttled account would be
				// enough to throttle everyone sharing the address.
				h.releaseAttempts(ctx, taken...)
				return nil, false
			}
			taken = append(taken, slot)
		}
	}

	return func() {
		if c.GetBool(attemptChargedKey) {
			return
		}
		settled, _ := c.Get(attemptSettledKey)
		settledKeys, _ := settled.([]string)
		keep := make([]attemptSlot, 0, len(taken))
		for _, slot := range taken {
			// A counter that was cleared outright has already settled this
			// attempt's slot along with everything else in it. Refunding it
			// would subtract from whatever has been reserved since.
			if slices.Contains(settledKeys, slot.key) {
				continue
			}
			keep = append(keep, slot)
		}
		h.releaseAttempts(ctx, keep...)
	}, true
}

// The read is the cheap refusal: a flood that is already over its ceiling is
// turned away without writing anything. The increment is the one that
// decides, because its returned count is the only value no concurrent attempt
// can have passed through unseen.
func (h *Handler) takeAttempt(ctx context.Context, c *gin.Context, key string, rule limitRule, username, addr string) (attemptSlot, bool) {
	now := time.Now().UTC()
	slot := attemptSlot{key: key, windowStart: now.Truncate(rule.window)}

	count, err := h.store.CountLoginAttempts(ctx, key, slot.windowStart)
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelError, "auth: login attempt lookup failed",
			slog.String("limit", rule.name), slog.String("error", err.Error()))
		h.limiterUnavailable(c, username, addr, rule)
		return attemptSlot{}, false
	}
	if count >= rule.max {
		h.denyAttempt(c, username, addr, rule, reasonRateLimited)
		return attemptSlot{}, false
	}

	taken, err := h.store.IncrLoginAttempts(ctx, key, slot.windowStart, now.Add(-attemptRetention))
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelError, "auth: login attempt record failed",
			slog.String("limit", rule.name), slog.String("error", err.Error()))
		h.limiterUnavailable(c, username, addr, rule)
		return attemptSlot{}, false
	}
	if taken > rule.max {
		h.releaseAttempts(ctx, slot)
		h.denyAttempt(c, username, addr, rule, reasonRateLimited)
		return attemptSlot{}, false
	}
	return slot, true
}

// Detached from the request: a caller who disconnects while their attempt is
// being decided still gets their slot back, and one who does not is charged
// either way.
func (h *Handler) releaseAttempts(ctx context.Context, slots ...attemptSlot) {
	ctx = context.WithoutCancel(ctx)
	for _, slot := range slots {
		if err := h.store.DecrLoginAttempts(ctx, slot.key, slot.windowStart); err != nil {
			h.logger.LogAttrs(ctx, slog.LevelError, "auth: login attempt release failed",
				slog.String("error", err.Error()))
		}
	}
}

// The credential was presented and rejected, so the attempt taken on
// admission stays taken.
func chargeAttempt(c *gin.Context) {
	c.Set(attemptChargedKey, true)
}

// Clearing the counter settles this attempt's slot in it too, and says so on
// the request: whoever clears a counter is the one who knows a refund against
// it would now come out of somebody else's reservation.
func (h *Handler) clearUserAttempts(c *gin.Context, username string) {
	if username == "" {
		return
	}
	keys := []string{h.userAddrAttemptKey(username, c.ClientIP()), userAttemptKey(username)}
	c.Set(attemptSettledKey, keys)
	for _, key := range keys {
		if err := h.store.ResetLoginAttempts(c.Request.Context(), key); err != nil {
			h.logger.LogAttrs(c.Request.Context(), slog.LevelWarn, "auth: login attempt reset failed",
				slog.String("error", err.Error()))
		}
	}
}

func (h *Handler) denyAttempt(c *gin.Context, username, addr string, rule limitRule, reason string) {
	h.logAuthFailure(c, username, addr, reason, slog.String("limit", rule.name))
	c.Header("Retry-After", retryAfterSeconds(rule.window))
	text := "Too many sign-in attempts from this address. Please wait and try again."
	if rule.name == limitByUser.name {
		text = "Too many sign-in attempts for this account. Please wait and try again."
	}
	refuse(c, http.StatusTooManyRequests,
		"too many attempts, please wait and try again",
		"Too many attempts",
		text)
}

func (h *Handler) limiterUnavailable(c *gin.Context, username, addr string, rule limitRule) {
	h.logAuthFailure(c, username, addr, reasonLimiterUnavailable, slog.String("limit", rule.name))
	refuse(c, http.StatusServiceUnavailable,
		"sign-in is unavailable right now, please try again later",
		"Sign-in is unavailable",
		"Telescope cannot check sign-in attempts right now, so it cannot let anyone sign in. The cause is in the server log.")
}

func refuse(c *gin.Context, status int, jsonMessage, title, text string) {
	if !acceptsHTML(c.Request) {
		c.AbortWithStatusJSON(status, response.New().MarkFailedMessage(jsonMessage))
		return
	}
	c.Status(status)
	c.Header("Content-Type", "text/html; charset=utf-8")
	_, _ = c.Writer.WriteString(`<!doctype html>
<html><head><meta charset="utf-8"><title>Telescope</title></head>
<body style="font-family:system-ui;max-width:30rem;margin:4rem auto;padding:0 1rem">
<h1>` + title + `</h1>
<p>` + text + `</p>
</body></html>`)
	c.Abort()
}

func retryAfterSeconds(window time.Duration) string {
	return strconv.Itoa(int(window.Seconds()))
}
