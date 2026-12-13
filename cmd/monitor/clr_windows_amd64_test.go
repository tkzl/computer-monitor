//go:build lhm

package main

import (
	"flag"
	"runtime"
	"testing"
	"time"
)

var probeLive = flag.Bool("probe-live", false, "test the bundled CPU package sensors")

func TestSensorBridgeLive(t *testing.T) {
	if !*probeLive {
		t.Skip("opt-in live sensor probe")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("MONITOR_NO_GUI", "1")
	read, status := openIntegratedSensors()
	if read == nil {
		t.Fatal("integrated sensors unavailable", status)
	}
	defer read(true)
	for i := 0; i < 3; i++ {
		rows, err := read(false)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Value != nil {
				t.Log(r.Identifier, r.Name, r.SensorType, *r.Value)
			}
		}
		if i == 2 {
			p := packageReading(rows, "LibreHardwareMonitorLib", time.Now())
			if p == nil || p.temp == nil || p.watts == nil {
				t.Fatal("incomplete CPU package readings")
			}
		} else {
			time.Sleep(time.Second)
		}
	}
}
