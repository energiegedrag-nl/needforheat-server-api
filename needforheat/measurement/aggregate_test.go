package measurement

import (
	"math"
	"testing"
	"time"

	"github.com/energiegedrag-nl/needforheat-server-api/needforheat"
	"github.com/energiegedrag-nl/needforheat-server-api/needforheat/property"
)

func amsterdam(t *testing.T) *time.Location {
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func m(id uint, at time.Time, value string) Measurement {
	return Measurement{Property: property.Property{ID: id}, Time: needforheat.Time(at), Value: value}
}

func TestBucketStartInTimeZone(t *testing.T) {
	loc := amsterdam(t)
	// Saturday 12 December 2026, 14:35 in Amsterdam (13:35 UTC).
	at := time.Date(2026, 12, 12, 13, 35, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"5m":    time.Date(2026, 12, 12, 14, 35, 0, 0, loc),
		"15m":   time.Date(2026, 12, 12, 14, 30, 0, 0, loc),
		"hour":  time.Date(2026, 12, 12, 14, 0, 0, 0, loc),
		"day":   time.Date(2026, 12, 12, 0, 0, 0, 0, loc),
		"week":  time.Date(2026, 12, 7, 0, 0, 0, 0, loc),
		"month": time.Date(2026, 12, 1, 0, 0, 0, 0, loc),
	}
	for unit, want := range cases {
		if got := BucketStart(at, unit, loc); !got.Equal(want) {
			t.Errorf("%s: got %v, want %v", unit, got, want)
		}
	}
}

func TestDaysAcrossSummerTime(t *testing.T) {
	loc := amsterdam(t)
	// 29 March 2026 has 23 hours, 25 October 2026 has 25.
	short := BucketStart(time.Date(2026, 3, 29, 12, 0, 0, 0, loc), "day", loc)
	if d := BucketEnd(short, "day", loc).Sub(short); d != 23*time.Hour {
		t.Errorf("29 March: %v", d)
	}
	long := BucketStart(time.Date(2026, 10, 25, 12, 0, 0, 0, loc), "day", loc)
	if d := BucketEnd(long, "day", loc).Sub(long); d != 25*time.Hour {
		t.Errorf("25 October: %v", d)
	}
	// The repeated hour 02:00–03:00 on 25 October is two buckets, not one.
	first := BucketStart(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), "hour", loc)
	second := BucketStart(time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC), "hour", loc)
	if first.Equal(second) {
		t.Errorf("repeated hour merged: %v", first)
	}
}

func TestAggregateMeanMinMaxLast(t *testing.T) {
	loc := amsterdam(t)
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC) // 10:00 in Amsterdam
	ms := []Measurement{
		m(1, base.Add(50*time.Minute), "22"),
		m(1, base.Add(10*time.Minute), "20"),
		m(1, base.Add(30*time.Minute), "21,5"),
		m(1, base.Add(70*time.Minute), "19"),
		m(2, base.Add(5*time.Minute), "on"),
	}
	buckets, err := Aggregate(ms, "hour", loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 3 {
		t.Fatalf("got %d buckets", len(buckets))
	}
	b := buckets[0]
	if b.PropertyID != 1 || b.N != 3 || math.Abs(*b.Mean-63.5/3) > 1e-9 || *b.Min != 20 || *b.Max != 22 || b.Last != "22" {
		t.Errorf("first bucket: %+v mean %v", b, *b.Mean)
	}
	if !time.Time(b.Time).Equal(time.Date(2026, 12, 12, 10, 0, 0, 0, loc)) || !time.Time(b.End).Equal(time.Date(2026, 12, 12, 11, 0, 0, 0, loc)) {
		t.Errorf("first bucket times: %v – %v", time.Time(b.Time), time.Time(b.End))
	}
	if buckets[1].N != 1 || buckets[1].Last != "19" {
		t.Errorf("second bucket: %+v", buckets[1])
	}
	if text := buckets[2]; text.Mean != nil || text.Min != nil || text.Last != "on" {
		t.Errorf("text bucket: %+v", text)
	}
}

func TestAggregateRejectsUnknownUnit(t *testing.T) {
	if _, err := Aggregate(nil, "year", time.UTC); err == nil {
		t.Error("expected an error")
	}
}
