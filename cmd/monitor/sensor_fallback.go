//go:build !windows || !amd64 || !lhm

package main

func openIntegratedSensors() (sensorRead, string) { return nil, "" }
