package engine

import (
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
)

const fsctlSetSparse = 0x000900C4

// setSparse stops NTFS from zero-filling everything before the first write at
// a high offset, which would otherwise stall multi-segment downloads.
func setSparse(f *os.File, on bool) error {
	in := []byte{0}
	if on {
		in[0] = 1
	}
	var ret uint32
	return windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlSetSparse, &in[0], 1, nil, 0, &ret, nil)
}

func freeSpace(dir string) (int64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var avail uint64
	if err := windows.GetDiskFreeSpaceEx(p, &avail, nil, nil); err != nil {
		return 0, err
	}
	return int64(avail), nil
}

// FreeSpace is how much still fits on the drive that holds dir.
func FreeSpace(dir string) (int64, error) { return freeSpace(dir) }

// FileError gives a problem with the disk its code.
func FileError(err error) error {
	var e *Error
	switch {
	case errors.As(err, &e):
		return err
	case isDiskFull(err):
		return fatal(CodeDiskFull, err)
	}
	return fatal(CodeFile, err)
}

func isDiskFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}

// MarkFromInternet adds the same tag browsers add, so SmartScreen and Office
// Protected View keep working for files this program downloads.
func MarkFromInternet(path string) {
	_ = os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644)
}

// Finalize moves a finished file to its final name without overwriting anything.
func Finalize(part, dir, name string) (string, error) {
	var err error
	for try := range 20 {
		for n := 0; ; n++ {
			cand := numbered(name, n)
			dst := filepath.Join(dir, cand)
			if exists(dst) {
				continue
			}
			from, e1 := windows.UTF16PtrFromString(part)
			to, e2 := windows.UTF16PtrFromString(dst)
			if err = errors.Join(e1, e2); err != nil {
				return "", err
			}
			// No REPLACE_EXISTING flag: a file that appears meanwhile is kept.
			err = windows.MoveFileEx(from, to, 0)
			if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
				continue
			}
			if err == nil {
				return cand, nil
			}
			break
		}
		// Antivirus scanners often hold a new file for a moment.
		time.Sleep(time.Duration(50+25*try) * time.Millisecond)
	}
	return "", err
}
