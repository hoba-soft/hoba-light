package atomicfile

import "golang.org/x/sys/windows"

func PublishNew(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// MOVEFILE_REPLACE_EXISTING is intentionally absent.
	return windows.MoveFileEx(source, target, windows.MOVEFILE_WRITE_THROUGH)
}
