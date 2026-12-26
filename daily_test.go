package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDailyTotals(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Nicosia")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 25, 23, 59, 40, 0, zone)
	var d dailyStats
	path := filepath.Join(t.TempDir(), "daily.json")
	d.load(path)
	d.observe(start, true)
	end := start.Add(time.Minute)
	d.observe(end, false)
	v := d.view(end)
	if v.DaysObserved != 2 || v.TodayMS != 40000 || v.AverageMS != 30000 {
		t.Fatal(v)
	}
	var resumed dailyStats
	resumed.load(path)
	if resumed.view(end) != v {
		t.Fatal("failed to restore totals")
	}
	next := end.AddDate(0, 0, 1)
	resumed.observe(next, false)
	v = resumed.view(next)
	if v.DaysObserved != 3 || v.AverageMS != 20000 || v.TodayMS != 0 {
		t.Fatal(v)
	}
	resumed.observe(next, true)
	resumed.observe(next.Add(time.Hour), false)
	if resumed.view(next.Add(time.Hour)).TodayMS != 3600000 {
		t.Fatal("lost long session")
	}
	later := start.AddDate(0, 0, 30)
	resumed.observe(later, false)
	if resumed.view(later).DaysObserved != 30 {
		t.Fatal("rolling window")
	}
}
