//go:build windows

package app

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32           = windows.NewLazySystemDLL("shell32.dll")
	procFileOperation = shell32.NewProc("SHFileOperationW")
)

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func takeBlob(d *windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(d.Data)))
	return append([]byte(nil), unsafe.Slice(d.Data, d.Size)...)
}

func protect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return takeBlob(&out), nil
}

func unprotect(b []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return takeBlob(&out), nil
}

func recycle(paths []string) error {
	var from []uint16
	for _, p := range paths {
		u, err := windows.UTF16FromString(filepath.Clean(p))
		if err != nil {
			return err
		}
		from = append(from, u...)
	}
	from = append(from, 0)
	op := struct {
		hwnd    uintptr
		fn      uint32
		from    *uint16
		to      *uint16
		flags   uint16
		aborted int32
		names   uintptr
		title   *uint16
	}{fn: 3, from: &from[0],
		flags: 0x40 | 0x10 | 0x4 | 0x400 | 0x4000}
	if r, _, _ := procFileOperation.Call(uintptr(unsafe.Pointer(&op))); r != 0 {
		return fmt.Errorf("suppression impossible (fichier utilisé ou protégé ?)")
	}
	if op.aborted != 0 {
		return fmt.Errorf("suppression annulée")
	}
	return nil
}

func shellOpen(target string) error {
	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, p, nil, nil, windows.SW_SHOWNORMAL)
}

func folderTarget(dir string) string { return strings.TrimRight(filepath.Clean(dir), `\`) + `\` }

func openFolder(dir string) error { return shellOpen(folderTarget(dir)) }

func markFromInternet(file string) error {
	return os.WriteFile(file+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o600)
}

func openWith(program, file string) error { return exec.Command(program, file).Start() }

func isHidden(fi fs.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0
}

type place struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Kind string `json:"kind"`
}

func places() []place {
	var out []place
	for _, k := range []struct {
		name string
		id   *windows.KNOWNFOLDERID
	}{{"Bureau", windows.FOLDERID_Desktop}, {"Documents", windows.FOLDERID_Documents},
		{"Téléchargements", windows.FOLDERID_Downloads}, {"Dossier personnel", windows.FOLDERID_Profile}} {
		if p, err := windows.KnownFolderPath(k.id, 0); err == nil {
			out = append(out, place{k.name, p, "folder"})
		}
	}
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			d := string(rune('A'+i)) + `:\`
			out = append(out, place{"Disque " + d[:2], d, "drive"})
		}
	}
	return out
}
