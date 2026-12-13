package main

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yusufpapurcu/wmi"
)

type packageSensor struct {
	Identifier, Name, SensorType string
	Value                        *float32
}

type packagePoint struct {
	at          time.Time
	source      string
	temp, watts *float64
}

var latestPackage atomic.Pointer[packagePoint]

// Use the first physical CPU only. Ignore GPU, core, limit and estimated values.
func packageReading(rows []packageSensor, source string, at time.Time) *packagePoint {
	p := &packagePoint{at: at, source: source}
	for _, r := range rows {
		parts := strings.Split(strings.Trim(r.Identifier, "/"), "/")
		if len(parts) != 4 || (parts[0] != "intelcpu" && parts[0] != "amdcpu") || parts[1] != "0" ||
			!strings.EqualFold(r.Name, "CPU Package") || r.Value == nil {
			continue
		}
		v := float64(*r.Value)
		switch r.SensorType {
		case "Temperature":
			if parts[2] == "temperature" && v > 0 && v <= 130 {
				p.temp = &v
			}
		case "Power":
			if parts[2] == "power" && v >= 0 && v <= 1500 {
				p.watts = &v
			}
		}
	}
	if p.temp == nil && p.watts == nil {
		return nil
	}
	return p
}

func pollPackage(ctx context.Context) {
	for {
		var p *packagePoint
		for _, source := range []string{"LibreHardwareMonitor", "OpenHardwareMonitor"} {
			var rows []packageSensor
			at := time.Now()
			if (&wmi.Client{PtrNil: true}).Query("SELECT Identifier, Name, SensorType, Value FROM Sensor WHERE Name='CPU Package'", &rows, nil, "root/"+source) == nil {
				p = packageReading(rows, source, at)
				if p != nil {
					break
				}
			}
		}
		latestPackage.Store(p)
		delay := time.Second
		if p == nil {
			delay = 30 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (p *packagePoint) fresh(now time.Time) bool {
	return p != nil && now.Sub(p.at) >= 0 && now.Sub(p.at) <= 3*time.Second
}

func (t *TemperatureStats) applyPackage(p *packagePoint, now time.Time) {
	if !p.fresh(now) {
		return
	}
	t.CPUSource = p.source
	if p.temp != nil {
		t.CPUTempAvail = true
		t.CPUTemp = round1(*p.temp)
	}
	if p.watts != nil {
		t.CPUPowerAvail = true
		t.CPUPower = round1(*p.watts)
	}
}
