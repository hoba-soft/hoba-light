package sourceplugin

import (
	"errors"
	"os"
)

var ErrNotRegularFile = errors.New("path is not a regular file")

// openRegularFile follows the path, then checks the opened descriptor rather
// than trusting metadata read before the open. Callers compare its identity
// with any earlier path observation when they need to reject replacement.
func OpenRegularFile(name string) (*os.File, os.FileInfo, error) {
	file, err := openForInspection(name)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = &os.PathError{Op: "open", Path: name, Err: ErrNotRegularFile}
	}
	if err != nil {
		return nil, nil, errors.Join(err, file.Close())
	}
	return file, info, nil
}
