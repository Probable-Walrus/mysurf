package mapstore

import (
	"bufio"
	"compress/bzip2"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"surflauncher/internal/catalog"
)

const maxTries = 4

var errGone = errors.New("the mirror doesn't have this file")

func (s *Store) download(ctx context.Context, url string, m catalog.Map, part string, progress func(got, total int64)) error {
	f, err := os.Create(part)
	if err != nil {
		return &Problem{"Couldn't write to the server's map folder.", err}
	}
	defer f.Close()
	net := &stream{ctx: ctx, s: s, url: url, total: m.DownloadSize, progress: progress}
	defer net.close()
	disk, sum := &diskWriter{f: f}, sha1.New()
	// One byte more than expected is enough to know it is wrong, however much it would unpack to.
	n, err := io.Copy(io.MultiWriter(disk, sum), io.LimitReader(bzip2.NewReader(bufio.NewReaderSize(net, 256<<10)), m.Size+1))
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case disk.err != nil:
		return &Problem{"Couldn't save the map. The disk may be full.", disk.err}
	case errors.Is(net.err, errGone):
		return &Problem{"The map mirror doesn't have this map any more.", net.err}
	case net.err != nil:
		return &Problem{"The map mirror didn't answer. Check your internet connection and try again.", net.err}
	case err != nil || n != m.Size || hex.EncodeToString(sum.Sum(nil)) != m.SHA1:
		return &Problem{"The download was damaged or a different version, so it was thrown away. Try again.", err}
	}
	if err := f.Close(); err != nil {
		return &Problem{"Couldn't save the map. The disk may be full.", err}
	}
	return nil
}

type diskWriter struct {
	f   *os.File
	err error
}

func (d *diskWriter) Write(b []byte) (int, error) {
	n, err := d.f.Write(b)
	d.err = err
	return n, err
}

type stream struct {
	ctx      context.Context
	s        *Store
	url      string
	total    int64
	progress func(got, total int64)

	got    int64
	tries  int
	body   io.ReadCloser
	cancel context.CancelFunc
	timer  *time.Timer
	length int64
	err    error
}

func (r *stream) Read(b []byte) (int, error) {
	for {
		if r.body == nil {
			if err := r.open(); err != nil {
				if !r.again(err) {
					return 0, r.err
				}
				continue
			}
		}
		r.timer.Reset(r.s.stall)
		n, err := r.body.Read(b)
		r.timer.Stop()
		if n > 0 {
			r.tries = 0
			r.got += int64(n)
			r.progress(min(r.got, r.total), r.total)
			return n, nil
		}
		if err == io.EOF && (r.length < 0 || r.got >= r.length) {
			return 0, io.EOF
		}
		if err != nil {
			r.close()
			if !r.again(err) {
				return 0, r.err
			}
		}
	}
}

func (r *stream) again(err error) bool {
	r.tries++
	if r.ctx.Err() != nil {
		r.err = r.ctx.Err()
	} else if errors.Is(err, errGone) || r.tries >= maxTries {
		r.err = err
	}
	if r.err != nil {
		return false
	}
	select {
	case <-time.After(r.s.retryWait * time.Duration(r.tries)):
		return true
	case <-r.ctx.Done():
		r.err = r.ctx.Err()
		return false
	}
}

func (r *stream) open() error {
	ctx, cancel := context.WithCancel(r.ctx)
	r.cancel, r.timer = cancel, time.AfterFunc(r.s.stall, cancel)
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return err
	}
	q.Header.Set("User-Agent", "SurfLauncher")
	q.Header.Set("Accept-Encoding", "identity") // maps are already packed, and positions must match the real file
	if r.got > 0 {
		q.Header.Set("Range", fmt.Sprintf("bytes=%d-", r.got))
	}
	res, err := r.s.client.Do(q)
	if err != nil {
		r.close()
		return err
	}
	r.body = res.Body
	switch {
	case res.StatusCode == http.StatusPartialContent && r.got > 0:
	case res.StatusCode == http.StatusOK:
		r.length = res.ContentLength
		// The mirror ignored our place and started again: skip what we have.
		if _, err := io.CopyN(io.Discard, touching{r}, r.got); err != nil {
			r.close()
			return err
		}
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		r.close()
		return errGone
	default:
		r.close()
		return errors.New(res.Status)
	}
	return nil
}

type touching struct{ r *stream }

func (t touching) Read(b []byte) (int, error) {
	t.r.timer.Reset(t.r.s.stall)
	return t.r.body.Read(b)
}

func (r *stream) close() {
	if r.body != nil {
		r.body.Close()
		r.body = nil
	}
	if r.cancel != nil {
		r.timer.Stop()
		r.cancel()
	}
}
