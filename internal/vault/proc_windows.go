//go:build windows

package vault

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func hideWindow(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

func isMounted(point string) bool {
	_, err := os.Stat(point + `\`)
	return err == nil
}

var (
	jobOnce sync.Once
	job     windows.Handle
)

// bindToParent lega il processo a RondoBackup con un job di Windows: se
// RondoBackup termina in qualsiasi modo (anche forzato o per un crash),
// Windows chiude il job e termina rclone, così l'unità non resta montata
// senza nessuno che la controlli. Le modifiche non ancora caricate restano
// nella cache e vengono caricate al prossimo sblocco.
func bindToParent(cmd *exec.Cmd) {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return
		}
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			windows.CloseHandle(h)
			return
		}
		job = h
	})
	if job == 0 || cmd.Process == nil {
		return
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(p)
	_ = windows.AssignProcessToJobObject(job, p)
}

// KillStray termina i processi rclone avviati da questo stesso eseguibile e
// rimasti senza RondoBackup (versioni precedenti chiuse in modo forzato).
// Va chiamata solo dall'unica istanza in esecuzione. Restituisce quanti
// processi ha terminato.
func KillStray(bin string) int {
	if bin == "" {
		return 0
	}
	want, err := filepath.Abs(bin)
	if err != nil {
		return 0
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	n := 0
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), filepath.Base(want)) {
			continue
		}
		p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, e.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, windows.MAX_LONG_PATH)
		size := uint32(len(buf))
		if windows.QueryFullProcessImageName(p, 0, &buf[0], &size) == nil &&
			strings.EqualFold(windows.UTF16ToString(buf[:size]), want) {
			if windows.TerminateProcess(p, 1) == nil {
				n++
			}
		}
		windows.CloseHandle(p)
	}
	return n
}
