//go:build lhm

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

//go:embed sensor-runtime.zip
var sensorBundle []byte

func openIntegratedSensors() (sensorRead, string) {
	if os.Getenv("MONITOR_LHM") == "0" {
		return nil, ""
	}
	if !pawnInstalled() && !offerPawnInstall() {
		return nil, "未安装 PawnIO"
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, "请以管理员身份运行以读取 CPU 封装"
	}
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err == nil {
		var dir string
		dir, err = unpackSensors(filepath.Join(root, "ComputerMonitor", "Sensors"), sensorBundle)
		if err == nil {
			var read sensorRead
			read, err = loadSensorBridge(dir)
			if err == nil {
				return read, ""
			}
		}
	}
	log.Printf("LibreHardwareMonitorLib: %v", err)
	return nil, "内置 CPU 采集模块加载失败"
}

// Reuse only a complete, verified directory. Never load DLLs from the working directory.
func unpackSensors(root string, blob []byte) (string, error) {
	archive, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return "", err
	}
	hashes := map[string]string{}
	for _, f := range archive.File {
		if f.Name != "hashes.json" {
			continue
		}
		r, e := f.Open()
		if e != nil {
			return "", e
		}
		err = json.NewDecoder(r).Decode(&hashes)
		r.Close()
		if err != nil {
			return "", err
		}
	}
	if len(hashes) == 0 || len(hashes)+1 != len(archive.File) {
		return "", fmt.Errorf("invalid runtime manifest")
	}
	dir := filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256(blob))[:24])
	if validSensors(dir, hashes) {
		return dir, nil
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(root, "install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	for _, f := range archive.File {
		if f.Name == "hashes.json" {
			continue
		}
		if !filepath.IsLocal(f.Name) || filepath.Base(f.Name) != f.Name || hashes[f.Name] == "" {
			return "", fmt.Errorf("invalid runtime entry")
		}
		r, e := f.Open()
		if e != nil {
			return "", e
		}
		dst, e := os.OpenFile(filepath.Join(tmp, f.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			r.Close()
			return "", e
		}
		_, e = io.Copy(dst, r)
		r.Close()
		closeErr := dst.Close()
		if e != nil {
			return "", e
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	if !validSensors(tmp, hashes) {
		return "", fmt.Errorf("runtime checksum mismatch")
	}
	if err = os.Rename(tmp, dir); err != nil && !validSensors(dir, hashes) {
		return "", err
	}
	return dir, nil
}

func validSensors(dir string, hashes map[string]string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(hashes) {
		return false
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || hashes[e.Name()] == "" {
			return false
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return false
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil || !strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), hashes[e.Name()]) {
			return false
		}
	}
	return true
}
