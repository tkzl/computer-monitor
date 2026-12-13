package main

import (
	"context"
	"runtime"
	"strings"
	"sync"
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
var packageStatus atomic.Pointer[string]
var packageDone = make(chan struct{})
var packageStop = make(chan struct{})
var stopPackage = sync.OnceFunc(func() { close(packageStop) })

type sensorRead func(closeOnly bool) ([]packageSensor, error)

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
			if parts[2] == "power" && v > 0 && v <= 1500 {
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
	defer close(packageDone)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	read, status := openIntegratedSensors()
	if read != nil {
		defer read(true)
	}
	packageStatus.Store(&status)
	var nextWMI time.Time
	for {
		var p *packagePoint
		if read != nil {
			at := time.Now()
			rows, err := read(false)
			if err == nil {
				p = packageReading(rows, "LibreHardwareMonitorLib", at)
			}
			if p == nil {
				msg := "CPU 封装无读数，请检查 PawnIO"
				packageStatus.Store(&msg)
			}
		}
		if p == nil && !time.Now().Before(nextWMI) {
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
			if p == nil {
				nextWMI = time.Now().Add(30 * time.Second)
			}
		}
		latestPackage.Store(p)
		delay := time.Second
		if p == nil && read == nil {
			delay = 30 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-packageStop:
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
		if status := packageStatus.Load(); status != nil {
			t.CPUStatus = *status
		}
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
