package jobs

import (
	"math"
	"testing"
	"time"
)

func TestRedisMillisRoundsUp(t *testing.T) {
	for d, want := range map[time.Duration]int64{
		1:                                      1,
		500 * time.Microsecond:                 1,
		time.Millisecond:                       1,
		time.Millisecond + 1:                   2,
		time.Hour:                              3_600_000,
		math.MaxInt64:                          math.MaxInt64/1_000_000 + 1,
		DefaultOnceKeep + 999*time.Microsecond: DefaultOnceKeep.Milliseconds() + 1,
	} {
		if got := redisMillis(d); got != want {
			t.Errorf("redisMillis(%s) = %d, want %d", d, got, want)
		}
	}
}
