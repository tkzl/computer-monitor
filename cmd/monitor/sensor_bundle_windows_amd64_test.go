//go:build lhm

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSensorBundle(t *testing.T) {
	root := t.TempDir()
	dir, err := unpackSensors(root, sensorBundle)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"MonitorSensors.dll", "LibreHardwareMonitorLib.dll", "coreclr.dll"} {
		if _, err = os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if reused, err := unpackSensors(root, sensorBundle); err != nil || dir != reused {
		t.Fatal("reuse", err)
	}
	if err = os.WriteFile(filepath.Join(dir, "MonitorSensors.dll"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = unpackSensors(root, sensorBundle); err == nil {
		t.Fatal("accepted altered DLL")
	}
}

func TestSkipDriverPrompt(t *testing.T) {
	t.Setenv("MONITOR_NO_GUI", "1")
	if offerPawnInstall() {
		t.Fatal("headless installation")
	}
	t.Setenv("MONITOR_LHM", "0")
	if read, status := openIntegratedSensors(); read != nil || status != "" {
		t.Fatal("disable ignored")
	}
	if bytesEqualHash([]byte("invalid")) {
		t.Fatal("accepted invalid driver")
	}
}
