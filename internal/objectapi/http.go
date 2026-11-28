// Package objectapi exposes opaque immutable objects. Maintenance stays behind the
// repository boundary and is never exposed as an HTTP operation.
package objectapi

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"syscall"
)

type Reader interface {
	io.Reader
	io.ReaderAt
	io.Closer
	Size() int64
}
type Repository interface {
	Create(string, io.Reader) error
	Open(string) (Reader, error)
	Sessions() ([]string, error)
	BeginRequest() (func(), error)
}

func ValidID(id string) bool {
	if len(id) != 65 || !strings.ContainsRune("BFS", rune(id[64])) {
		return false
	}
	_, err := hex.DecodeString(id[:64])
	return err == nil && id[:64] == strings.ToLower(id[:64])
}

func Handler(repo Repository) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessions := r.URL.Path == "/sessions"
		id := strings.TrimPrefix(r.URL.Path, "/objects/")
		if r.URL.RawQuery != "" || (!sessions && (id == r.URL.Path || !ValidID(id))) {
			http.Error(w, "invalid object address", 400)
			return
		}
		if (sessions && r.Method != http.MethodGet) || (!sessions && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodPut) {
			w.WriteHeader(405)
			return
		}
		release, err := repo.BeginRequest()
		if err != nil {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "storage busy; retry later", 503)
			return
		}
		defer release()
		if sessions {
			ids, err := repo.Sessions()
			if err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			if ids == nil {
				ids = []string{}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(ids)
			return
		}
		if r.Method == http.MethodPut {
			err = repo.Create(id, r.Body)
			switch {
			case errors.Is(err, fs.ErrExist):
				http.Error(w, "object already exists", 409)
			case err != nil:
				http.Error(w, err.Error(), 500)
			default:
				w.WriteHeader(201)
			}
			return
		}
		obj, err := repo.Open(id)
		if errors.Is(err, fs.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer obj.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", fmt.Sprint(obj.Size()))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		if err := copyObject(w, obj); err != nil {
			panic(http.ErrAbortHandler)
		}
	})
}

func copyObject(w io.Writer, obj Reader) error {
	n, err := io.Copy(w, obj)
	var call *os.SyscallError
	size := obj.Size()
	if n >= 0 && n < size && errors.As(err, &call) && call.Syscall == "sendfile" && errors.Is(call.Err, syscall.EPERM) {
		// net/http may have written an initial prefix before sendfile was
		// denied. Resume from the reported byte count with ordinary reads.
		remaining := size - n
		var copied int64
		copied, err = io.Copy(w, io.NewSectionReader(obj, n, remaining))
		if err == nil && copied != remaining {
			err = io.ErrUnexpectedEOF
		}
	}
	return err
}
