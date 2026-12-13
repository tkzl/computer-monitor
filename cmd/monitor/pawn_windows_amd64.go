//go:build lhm

package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const pawnURL = "https://github.com/namazso/PawnIO.Setup/releases/download/2.2.0/PawnIO_setup.exe"
const pawnHash = "1f519a22e47187f70a1379a48ca604981c4fcf694f4e65b734aaa74a9fba3032"

func pawnInstalled() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\PawnIO`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func offerPawnInstall() bool {
	if !guiEnabled() || os.Getenv("MONITOR_PAWN_PROMPT") == "0" {
		return false
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\ComputerMonitor`, registry.QUERY_VALUE|registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		if skip, _, _ := k.GetIntegerValue("SkipPawnIO"); skip == 1 && os.Getenv("MONITOR_PAWN_PROMPT") != "1" {
			return false
		}
	}
	title := wide("电脑运行监控 · CPU 传感器")
	choice, _ := windows.MessageBox(0, wide("读取 CPU 封装温度和功耗需要 PawnIO 内核驱动和管理员权限。\n是否从 GitHub 下载并安装官方签名版 PawnIO 2.2.0？\n\n是：核验后请求 Windows 授权。\n否：不再提示。取消：本次跳过。\n跳过不影响其他监控功能。"), title, windows.MB_YESNOCANCEL|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON3)
	if choice == 7 && err == nil {
		_ = k.SetDWordValue("SkipPawnIO", 1)
	}
	if choice != 6 {
		return false
	}
	if err := installPawn(); err != nil {
		log.Printf("PawnIO: %v", err)
		windows.MessageBox(0, wide("未能完成 PawnIO 安装。其他功能可继续使用。\n可从 https://pawnio.eu/ 手动安装官方签名版。"), title, windows.MB_OK|windows.MB_ICONWARNING)
		return false
	}
	return true
}

func installPawn() error {
	client := http.Client{Timeout: 90 * time.Second}
	resp, err := client.Get(pawnURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("PawnIO: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != pawnHash {
		return fmt.Errorf("PawnIO checksum mismatch")
	}
	dir, err := os.MkdirTemp("", "monitor-pawn-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "PawnIO_setup.exe")
	if err = os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	// Hold the verified file against changes until the installer starts.
	h, err := windows.CreateFile(wide(path), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	check, err := os.ReadFile(path)
	if err != nil || !bytesEqualHash(check) {
		return fmt.Errorf("PawnIO file changed")
	}
	info := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: wide(path)}
	trust := windows.WinTrustData{Size: uint32(unsafe.Sizeof(windows.WinTrustData{})), UIChoice: windows.WTD_UI_NONE, UnionChoice: windows.WTD_CHOICE_FILE,
		StateAction: windows.WTD_STATEACTION_VERIFY, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&info)}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	trust.StateAction = windows.WTD_STATEACTION_CLOSE
	windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	if err != nil {
		return err
	}
	if err = windows.ShellExecute(0, wide("runas"), wide(path), wide("-install"), wide(dir), windows.SW_SHOWNORMAL); err != nil {
		return err
	}
	for i := 0; i < 120; i++ {
		time.Sleep(time.Second)
		if pawnInstalled() {
			return nil
		}
	}
	return fmt.Errorf("PawnIO service not detected")
}

func bytesEqualHash(data []byte) bool { return fmt.Sprintf("%x", sha256.Sum256(data)) == pawnHash }
