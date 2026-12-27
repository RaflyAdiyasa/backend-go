package handler

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const (
	s3Timeout   = 15 * time.Second
	maxLogBytes = 5 << 20 // 5 MiB, dihitung setelah gzip dibuka
)

// S3API adalah bagian dari *s3.Client yang dipakai LogHandler.
type S3API interface {
	s3.ListObjectsV2APIClient
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// ─── Log ───────────────────────────────────────────────────────────────────

// LogHandler menampilkan log CodeBuild terbaru dari S3.
type LogHandler struct {
	client S3API
	bucket string
	prefix string
}

func NewLogHandler(client S3API, bucket, prefix string) *LogHandler {
	return &LogHandler{client: client, bucket: bucket, prefix: prefix}
}

func (h *LogHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	obj, err := h.latestObject(r.Context())
	if err != nil {
		s3Failed(w, err)
		return
	}
	if obj == nil {
		http.Error(w, "no build log found", http.StatusNotFound)
		return
	}

	// Context harus tetap hidup sampai body selesai dibaca, bukan hanya
	// sampai GetObject kembali.
	ctx, cancel := context.WithTimeout(r.Context(), s3Timeout)
	defer cancel()

	out, err := h.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(h.bucket),
		Key:    obj.Key,
	})
	if err != nil {
		s3Failed(w, fmt.Errorf("get %q: %w", aws.ToString(obj.Key), err))
		return
	}
	defer out.Body.Close()

	body, err := plainReader(out.Body)
	if err != nil {
		s3Failed(w, fmt.Errorf("read %q: %w", aws.ToString(obj.Key), err))
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Log-Key", aws.ToString(obj.Key))
	w.Header().Set("X-Log-Time", aws.ToTime(obj.LastModified).UTC().Format(time.RFC3339))

	if _, err := io.Copy(w, io.LimitReader(body, maxLogBytes)); err != nil {
		log.Printf("Log endpoint: stream %q: %v\n", aws.ToString(obj.Key), err)
		// Status 200 sudah terkirim. Putuskan koneksi agar client tahu isi
		// log tidak lengkap; net/http membatasi dampaknya ke request ini.
		panic(http.ErrAbortHandler)
	}
}

// latestObject mencari object dengan LastModified terbaru di semua halaman.
// Hasilnya nil jika belum ada log.
func (h *LogHandler) latestObject(ctx context.Context) (*types.Object, error) {
	pages := s3.NewListObjectsV2Paginator(h.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(h.bucket),
		Prefix: aws.String(h.prefix),
	})

	var latest *types.Object
	for pages.HasMorePages() {
		page, err := nextPage(ctx, pages)
		if err != nil {
			return nil, fmt.Errorf("list %q: %w", h.prefix, err)
		}
		for i := range page.Contents {
			obj := &page.Contents[i]
			if strings.HasSuffix(aws.ToString(obj.Key), "/") {
				continue
			}
			if latest == nil || aws.ToTime(obj.LastModified).After(aws.ToTime(latest.LastModified)) {
				latest = obj
			}
		}
	}
	return latest, nil
}

func nextPage(ctx context.Context, pages *s3.ListObjectsV2Paginator) (*s3.ListObjectsV2Output, error) {
	ctx, cancel := context.WithTimeout(ctx, s3Timeout)
	defer cancel()
	return pages.NextPage(ctx)
}

// plainReader membuka gzip berdasarkan dua byte pertama, bukan ekstensi file.
func plainReader(r io.Reader) (io.Reader, error) {
	br := bufio.NewReader(r)
	magic, err := br.Peek(2)
	if err != nil && !errors.Is(err, io.EOF) { // EOF: isi kurang dari 2 byte
		return nil, err
	}
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		return gzip.NewReader(br)
	}
	return br, nil
}

// s3Failed menulis detail error hanya ke log aplikasi.
func s3Failed(w http.ResponseWriter, err error) {
	log.Printf("Log endpoint: %v\n", err)
	http.Error(w, "failed to read build log", http.StatusBadGateway)
}
