package proxy

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
)

// localResponse answers a request with a file on disk (Map Local). A missing file or a folder is a 404.
func localResponse(path string) (*http.Response, error) {
	if runtime.GOOS == "windows" && len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:] // "/C:/x" -> "C:/x"
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return localNotFound(path), nil
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return localNotFound(path), nil
	}
	ct := mime.TypeByExtension(filepath.Ext(path))
	if ct == "" {
		head := make([]byte, 512)
		n, err := f.ReadAt(head, 0)
		if err != nil && err != io.EOF {
			f.Close()
			return nil, err
		}
		ct = http.DetectContentType(head[:n])
	}
	body := struct {
		io.Reader
		io.Closer
	}{io.LimitReader(f, info.Size()), f}
	return newLocalResponse(http.StatusOK, ct, info.Size(), body), nil
}

func localNotFound(path string) *http.Response {
	msg := []byte("Map Local: no existe el archivo " + path + "\n")
	return newLocalResponse(http.StatusNotFound, "text/plain; charset=utf-8", int64(len(msg)), io.NopCloser(bytes.NewReader(msg)))
}

func newLocalResponse(status int, contentType string, size int64, body io.ReadCloser) *http.Response {
	h := http.Header{}
	h.Set("Content-Type", contentType)
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Cache-Control", "no-store")
	return &http.Response{StatusCode: status, Header: h, ContentLength: size, Body: body}
}
