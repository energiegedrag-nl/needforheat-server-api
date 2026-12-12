package measurement

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	// Time zones are needed in a container without zoneinfo files.
	_ "time/tzdata"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
)

// Units a measurement series can be aggregated to: per 5 or 15 minutes, hour, day, week (from Monday) or month.
// Days, weeks and months start at midnight in the time zone of the request.
var AggregateUnits = []string{"5m", "15m", "hour", "day", "week", "month"}

// A Bucket is the aggregate of the measurements of one property in one time bucket: the mean, lowest and
// highest value of numeric values, and the last value with its time (for meters, which count up).
type Bucket struct {
	PropertyID uint             `json:"property_id"`
	Time       needforheat.Time `json:"time"`
	End        needforheat.Time `json:"end"`
	N          int              `json:"n"`
	Mean       *float64         `json:"mean,omitempty"`
	Min        *float64         `json:"min,omitempty"`
	Max        *float64         `json:"max,omitempty"`
	Last       string           `json:"last"`
	LastTime   needforheat.Time `json:"last_time"`
}

// ValidAggregateUnit reports whether unit is one of AggregateUnits.
func ValidAggregateUnit(unit string) bool {
	for _, u := range AggregateUnits {
		if u == unit {
			return true
		}
	}
	return false
}

// BucketStart returns the start of the bucket of the given unit that holds t, in loc.
func BucketStart(t time.Time, unit string, loc *time.Location) time.Time {
	t = t.In(loc)
	switch unit {
	case "5m", "15m", "hour":
		// Truncate in local time with the offset at t, so that buckets stay whole across a change of the offset
		// (summer time) and in zones with an offset of half an hour.
		d := map[string]time.Duration{"5m": 5 * time.Minute, "15m": 15 * time.Minute, "hour": time.Hour}[unit]
		_, offset := t.Zone()
		shift := time.Duration(offset) * time.Second
		return t.Add(shift).Truncate(d).Add(-shift).In(loc)
	case "day":
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	case "week":
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		back := (int(day.Weekday()) + 6) % 7 // days since Monday
		return day.AddDate(0, 0, -back)
	case "month":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
	}
	return t
}

// BucketEnd returns the end of the bucket of the given unit that starts at start.
func BucketEnd(start time.Time, unit string, loc *time.Location) time.Time {
	switch unit {
	case "5m":
		return start.Add(5 * time.Minute)
	case "15m":
		return start.Add(15 * time.Minute)
	case "hour":
		return start.Add(time.Hour)
	case "day":
		return start.In(loc).AddDate(0, 0, 1)
	case "week":
		return start.In(loc).AddDate(0, 0, 7)
	case "month":
		return start.In(loc).AddDate(0, 1, 0)
	}
	return start
}

// parseNumber reads a numeric value as uploaded ("21.4", " 3,5 "); ok is false for text.
func parseNumber(value string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(value), ",", ".", 1), 64)
	return v, err == nil
}

// Aggregate groups measurements per property and bucket of the given unit in loc. Buckets are returned per
// property in time order. Mean, Min and Max are left out for a bucket with a value that is not a number.
func Aggregate(measurements []Measurement, unit string, loc *time.Location) ([]Bucket, error) {
	if !ValidAggregateUnit(unit) {
		return nil, fmt.Errorf("unknown aggregate unit %q", unit)
	}
	sorted := make([]Measurement, len(measurements))
	copy(sorted, measurements)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Property.ID != sorted[j].Property.ID {
			return sorted[i].Property.ID < sorted[j].Property.ID
		}
		return time.Time(sorted[i].Time).Before(time.Time(sorted[j].Time))
	})

	buckets := make([]Bucket, 0)
	var current *Bucket
	var sum float64
	numeric := true
	flush := func() {
		if current == nil {
			return
		}
		if numeric {
			mean := sum / float64(current.N)
			current.Mean = &mean
		} else {
			current.Min, current.Max = nil, nil
		}
		buckets = append(buckets, *current)
		current = nil
	}

	for _, m := range sorted {
		t := time.Time(m.Time)
		start := BucketStart(t, unit, loc)
		if current == nil || current.PropertyID != m.Property.ID || !time.Time(current.Time).Equal(start) {
			flush()
			current = &Bucket{
				PropertyID: m.Property.ID,
				Time:       needforheat.Time(start),
				End:        needforheat.Time(BucketEnd(start, unit, loc)),
			}
			sum = 0
			numeric = true
		}
		current.N++
		current.Last = m.Value
		current.LastTime = m.Time
		v, ok := parseNumber(m.Value)
		if !ok {
			numeric = false
			continue
		}
		sum += v
		if current.Min == nil || v < *current.Min {
			lo := v
			current.Min = &lo
		}
		if current.Max == nil || v > *current.Max {
			hi := v
			current.Max = &hi
		}
	}
	flush()
	return buckets, nil
}
