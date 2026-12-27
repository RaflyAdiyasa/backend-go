package handler_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/course/backend-go/internal/handler"
)

var baseTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// fakeS3 mengembalikan satu elemen pages per panggilan ListObjectsV2.
type fakeS3 struct {
	pages   [][]types.Object
	bodies  map[string][]byte
	listErr error
	getErr  error
}

func (f *fakeS3) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	if aws.ToString(in.Bucket) != "bucket" || aws.ToString(in.Prefix) != "logs/" {
		return nil, errors.New("unexpected bucket or prefix")
	}
	if len(f.pages) == 0 {
		return &s3.ListObjectsV2Output{}, nil
	}
	i, _ := strconv.Atoi(aws.ToString(in.ContinuationToken))
	out := &s3.ListObjectsV2Output{Contents: f.pages[i]}
	if i+1 < len(f.pages) {
		out.IsTruncated = aws.Bool(true)
		out.NextContinuationToken = aws.String(strconv.Itoa(i + 1))
	}
	return out, nil
}

func (f *fakeS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	body, ok := f.bodies[aws.ToString(in.Key)]
	if !ok {
		return nil, errors.New("unexpected key " + aws.ToString(in.Key))
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func object(key string, age time.Duration) types.Object {
	return types.Object{Key: aws.String(key), LastModified: aws.Time(baseTime.Add(-age))}
}

func gzipped(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func getLog(f *fakeS3) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	handler.NewLogHandler(f, "bucket", "logs/").ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/log", nil))
	return w
}

// TestLogLatestAcrossPages memverifikasi pemilihan berdasarkan LastModified,
// bukan urutan nama atau halaman, dan key berakhiran "/" dilewati.
func TestLogLatestAcrossPages(t *testing.T) {
	newest := object("logs/b", 0)
	// Zona waktu selain UTC, untuk memastikan X-Log-Time dikonversi.
	newest.LastModified = aws.Time(baseTime.In(time.FixedZone("WIB", 7*60*60)))

	w := getLog(&fakeS3{
		pages: [][]types.Object{
			{object("logs/", -time.Hour), object("logs/a", 3*time.Hour)},
			{newest, object("logs/c", time.Hour)},
			{object("logs/z", 2*time.Hour)},
		},
		bodies: map[string][]byte{"logs/b": []byte("newest")},
	})

	if w.Code != http.StatusOK || w.Body.String() != "newest" {
		t.Fatalf("expected 200 newest, got %d %q", w.Code, w.Body.String())
	}
	for header, want := range map[string]string{
		"X-Log-Key":    "logs/b",
		"X-Log-Time":   "2026-01-02T03:04:05Z",
		"Content-Type": "text/plain; charset=utf-8",
	} {
		if got := w.Header().Get(header); got != want {
			t.Errorf("%s: expected %q, got %q", header, want, got)
		}
	}
}

// TestLogBody memverifikasi deteksi gzip dari isi file serta batas 5 MiB.
func TestLogBody(t *testing.T) {
	const limit = 5 << 20
	big := strings.Repeat("x", limit+1)

	tests := []struct {
		name, key string
		body      []byte
		want      string
	}{
		{"gzip tanpa ekstensi", "logs/a", gzipped(t, "hello gzip"), "hello gzip"},
		{"teks dengan ekstensi gz", "logs/a.gz", []byte("hello text"), "hello text"},
		{"isi satu byte", "logs/a", []byte("x"), "x"},
		{"isi kosong", "logs/a", nil, ""},
		{"gzip melebihi batas", "logs/a.gz", gzipped(t, big), big[:limit]},
		{"teks melebihi batas", "logs/a", []byte(big), big[:limit]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := getLog(&fakeS3{
				pages:  [][]types.Object{{object(tt.key, 0)}},
				bodies: map[string][]byte{tt.key: tt.body},
			})
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d", w.Code)
			}
			if got := w.Body.String(); got != tt.want {
				t.Fatalf("unexpected body: got %d bytes, want %d", len(got), len(tt.want))
			}
		})
	}
}

func TestLogNotFound(t *testing.T) {
	for name, pages := range map[string][][]types.Object{
		"kosong":       nil,
		"hanya folder": {{object("logs/", 0)}},
	} {
		t.Run(name, func(t *testing.T) {
			if w := getLog(&fakeS3{pages: pages}); w.Code != http.StatusNotFound {
				t.Fatalf("expected 404, got %d", w.Code)
			}
		})
	}
}

// TestLogS3Error memverifikasi detail error tidak bocor ke response.
func TestLogS3Error(t *testing.T) {
	secret := errors.New("AccessDenied: arn:aws:iam::123:role/secret")
	pages := [][]types.Object{{object("logs/a", 0)}}

	for name, f := range map[string]*fakeS3{
		"list gagal":        {listErr: secret},
		"get gagal":         {pages: pages, getErr: secret},
		"header gzip rusak": {pages: pages, bodies: map[string][]byte{"logs/a": {0x1f, 0x8b, 0x00}}},
	} {
		t.Run(name, func(t *testing.T) {
			w := getLog(f)
			if w.Code != http.StatusBadGateway {
				t.Fatalf("expected 502, got %d", w.Code)
			}
			if got := w.Body.String(); got != "failed to read build log\n" {
				t.Fatalf("unexpected body %q", got)
			}
			if got := w.Header().Get("X-Log-Key"); got != "" {
				t.Fatalf("unexpected X-Log-Key %q", got)
			}
		})
	}
}
