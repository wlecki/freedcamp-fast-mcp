package freedcamp

import (
	"context"
	"log"
	"sync"
	"time"

	// Zone data in the binary, for hosts without /usr/share/zoneinfo.
	_ "time/tzdata"
)

// zoneCache holds the zone of date-only fields (due and start dates).
// Freedcamp stores them as midnight in the account's zone, so reading them
// in the host's zone can give the day before or after.
type zoneCache struct {
	mu     sync.Mutex
	loc    *time.Location // nil until known
	failed sync.Once      // logs the first failed lookup only
}

// dateZone returns the zone for date-only fields: Config.TimeZone, else the
// current user's zone. It asks the API once and keeps the answer. If the
// request fails it uses the host zone for now and asks again next time. If
// the user has no zone we can load, it uses the host zone from then on.
func (c *Client) dateZone(ctx context.Context) *time.Location {
	z := c.zone
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.loc != nil {
		return z.loc
	}
	name, err := c.currentUserZone(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return time.Local // the call was cancelled, nothing to report
		}
		z.failed.Do(func() {
			log.Printf("can't read the account time zone (%v), using the host zone for dates until a lookup works", err)
		})
		return time.Local
	}
	loc, err := time.LoadLocation(name)
	if name == "" || err != nil {
		log.Printf("the account time zone %q can't be used, using the host zone for dates; set FREEDCAMP_TIMEZONE to fix", name)
		z.loc = time.Local
		return z.loc
	}
	z.loc = loc
	return loc
}

func (c *Client) currentUserZone(ctx context.Context) (string, error) {
	env, err := c.get(ctx, "users/current", nil)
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
