package httpserver

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"testing/fstest"
)

func TestStreamingGzipLimit(t *testing.T) {
	var data bytes.Buffer
	writer := gzip.NewWriter(&data)
	if _, err := io.WriteString(writer, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"test.gz": {Data: data.Bytes()}}
	for _, limit := range []int64{4, 5, 6} {
		t.Run(strconv.FormatInt(limit, 10), func(t *testing.T) {
			f, err := files.Open("test.gz")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			defer func() {
				cause := recover()
				if limit < 5 {
					if cause != http.ErrAbortHandler || int64(response.Body.Len()) > limit {
						t.Fatalf("expected aborted stream, cause=%v size=%d", cause, response.Body.Len())
					}
				} else if cause != nil || response.Body.String() != "hello" {
					t.Fatalf("unexpected response, cause=%v body=%q", cause, response.Body.String())
				}
			}()
			ServeGzip(response, httptest.NewRequest("GET", "/test", nil), "test", struct{ fs.File }{f}, info, limit)
		})
	}
}
