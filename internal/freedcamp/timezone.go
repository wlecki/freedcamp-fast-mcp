package freedcamp

import (
	"context"
	"log"
	"sync/atomic"
	"time"

	// Zone data in the binary, for hosts without /usr/share/zoneinfo.
	_ "time/tzdata"
)

// zoneRetry is how long a failed zone lookup is remembered before the
// next one.
const zoneRetry = 60 * time.Second

// zoneCache holds the zone of date-only fields (due and start dates).
// Freedcamp stores them as midnight in the account's zone, so reading them
// in the host's zone can give the day before or after.
type zoneCache struct {
	lock    chan struct{}                 // 1-slot channel, so waiting can stop on ctx
	loc     atomic.Pointer[time.Location] // nil until known
	retryAt time.Time                     // no lookup before this, after a failure
	retry   time.Duration                 // zoneRetry, shorter in tests
	failing bool                          // the last lookup failed
	logf    func(format string, args ...any)
}

func newZoneCache() *zoneCache {
	return &zoneCache{lock: make(chan struct{}, 1), retry: zoneRetry, logf: log.Printf}
}

// dateZone returns the zone for date-only fields: Config.TimeZone, else the
// current user's zone. It asks the API once and keeps the answer. If the
// request fails it uses the host zone and doesn't ask again for a minute.
// If the user has no zone we can load, it uses the host zone from then on.
func (c *Client) dateZone(ctx context.Context) *time.Location {
	z := c.zone
	if loc := z.loc.Load(); loc != nil {
		return loc
	}
	select {
	case z.lock <- struct{}{}:
	case <-ctx.Done():
		return time.Local // the call was cancelled, its result is dropped
	}
	defer func() { <-z.lock }()
	if loc := z.loc.Load(); loc != nil {
		return loc // found while we waited
	}
	if c.now().Before(z.retryAt) {
		return time.Local
	}
	name, err := c.currentUserZone(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return time.Local // cancelled, not a failed lookup
		}
		z.retryAt = c.now().Add(z.retry)
		if !z.failing {
			z.failing = true
			z.logf("can't read the account time zone (%v), using the host zone for dates and trying again in %v", err, z.retry)
		}
		return time.Local
	}
	if z.failing {
		z.failing = false
		z.logf("read the account time zone %q after earlier failures", name)
	}
	loc, err := time.LoadLocation(name)
	if name == "" || err != nil {
		z.logf("the account time zone %q can't be used, using the host zone for dates; set FREEDCAMP_TIMEZONE to fix", name)
		z.loc.Store(time.Local)
		return time.Local
	}
	z.loc.Store(loc)
	return loc
}

// currentUserZone asks once, with no retries: a failure costs one request
// and the caller falls back to the host zone.
func (c *Client) currentUserZone(ctx context.Context) (string, error) {
	env, err := c.getOnce(ctx, "users/current", nil)
	if err != nil {
		return "", err
	}
	raws, err := items[rawUser](env, "users")
	if err != nil || len(raws) == 0 {
		return "", err
	}
	return string(raws[0].Timezone), nil
}

// dater returns a function that turns a timestamp into YYYY-MM-DD in the
// account zone. The zone is looked up on the first real date, so a call
// with no dates sends no extra request, and a failed lookup is tried at
// most once per dater.
func (c *Client) dater(ctx context.Context) func(FlexInt) *string {
	var loc *time.Location
	return func(ts FlexInt) *string {
		if ts <= 0 {
			return nil
		}
		if loc == nil {
			loc = c.dateZone(ctx)
		}
		return tsToDate(ts, loc)
	}
}
