package main

import (
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestFlightRotation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 13, 23, 59, 59, 0, time.Local)
	s := &Stats{Time: float64(now.Unix()), CPU: CPUStats{Percent: 12.5}}
	g := &gpuPoint{now, [4]string{"47", "23.2", "1", "2400"}}
	r := flightRow(now, "a", s, g)
	if r[3] != "12.5" || r[12] != "47" {
		t.Fatal(r)
	}
	stale := flightRow(now.Add(time.Minute), "b", s, g)
	if stale[3] != "" || stale[12] != "" {
		t.Fatal(stale)
	}
	for _, v := range []time.Time{now, now, now.Add(time.Second)} {
		if e := flightWrite(dir, v, r); e != nil {
			t.Fatal(e)
		}
	}
	for date, n := range map[string]int{"2026-12-13": 3, "2026-12-14": 2} {
		f, e := os.Open(filepath.Join(dir, date+"-v2.csv"))
		if e != nil {
			t.Fatal(e)
		}
		rows, e := csv.NewReader(f).ReadAll()
		f.Close()
		if e != nil || len(rows) != n {
			t.Fatal(e, rows)
		}
	}
}
func TestFlightLive(t *testing.T) {
	if os.Getenv("FLIGHT_TEST_GPU") != "1" {
		t.Skip("optional NVIDIA integration test")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var gpu atomic.Pointer[gpuPoint]
	go pollGPU(ctx, &gpu)
	for i := 0; i < 3; i++ {
		time.Sleep(time.Second)
		g := gpu.Load()
		r := flightRow(time.Now(), "test", snapshot.Load(), g)
		t.Log(r)
		if i == 2 && (r[12] == "" || r[13] == "" || r[6] == "") {
			t.Fatal(r)
		}
	}
}
