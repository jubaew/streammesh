package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errNotTS = errors.New("source must be a plain HLS media playlist with MPEG-TS segments (no encryption, fMP4 or byte ranges)")

func checkSource(s string) error {
	if isURL(s) {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return errors.New("invalid source URL")
		}
		return nil
	}
	if strings.Contains(s, "://") || !filepath.IsAbs(s) {
		return errors.New("source must be an http(s) URL or an absolute file path")
	}
	return nil
}

type entry struct {
	uri      string
	sequence int
	duration time.Duration
	cut      bool
}

// parsePlaylist reads a media playlist. For a master playlist it returns the
// first variant.
func parsePlaylist(text string) (list []entry, variant string, target time.Duration, err error) {
	if !strings.HasPrefix(strings.TrimPrefix(text, "\ufeff"), "#EXTM3U") {
		return nil, "", 0, errors.New("source is not an HLS playlist")
	}
	sequence, duration, cut, master := 0, time.Duration(0), false, false
	target = 2 * time.Second
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		tag, value, _ := strings.Cut(line, ":")
		switch {
		case line == "":
		case tag == "#EXT-X-STREAM-INF":
			master = true
		case tag == "#EXT-X-MEDIA-SEQUENCE":
			sequence, _ = strconv.Atoi(value)
		case tag == "#EXT-X-TARGETDURATION":
			if n, _ := strconv.Atoi(value); n > 0 && n <= 30 {
				target = time.Duration(n) * time.Second
			}
		case tag == "#EXTINF":
			v, _, _ := strings.Cut(value, ",")
			f, e := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if e != nil || f <= 0 || f > 30 {
				return nil, "", 0, errors.New("invalid segment duration in source")
			}
			duration = time.Duration(f * float64(time.Second))
		case line == "#EXT-X-DISCONTINUITY":
			cut = true
		case tag == "#EXT-X-MAP", tag == "#EXT-X-BYTERANGE", tag == "#EXT-X-KEY" && !strings.Contains(value, "METHOD=NONE"):
			return nil, "", 0, errNotTS
		case line[0] == '#':
		case master:
			return nil, line, target, nil
		default:
			list = append(list, entry{line, sequence, duration, cut})
			sequence++
			duration, cut = 0, false
		}
	}
	return list, "", target, nil
}

func resolve(base, ref string) (string, error) {
	if isURL(base) {
		b, err := url.Parse(base)
		if err != nil {
			return "", err
		}
		u, err := b.Parse(ref)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return "", errors.New("invalid address in source playlist")
		}
		return u.String(), nil
	}
	// A local playlist only names files in its own directory or below.
	if !filepath.IsLocal(ref) {
		return "", errors.New("source playlist points outside its directory")
	}
	return filepath.Join(filepath.Dir(base), ref), nil
}

func (c *channel) load(client *http.Client, from string, limit int64) ([]byte, string, error) {
	var in io.ReadCloser
	if isURL(from) {
		ctx, cancel := context.WithTimeout(c.ctx, 15*time.Second)
		defer cancel()
		r, err := http.NewRequestWithContext(ctx, "GET", from, nil)
		if err != nil {
			return nil, "", errors.New("invalid source address")
		}
		resp, err := client.Do(r)
		if err != nil {
			// The error text would contain the address with its credentials.
			return nil, "", errors.New("source is not reachable")
		}
		in = resp.Body
		if resp.StatusCode != 200 {
			in.Close()
			return nil, "", fmt.Errorf("source answered HTTP %d", resp.StatusCode)
		}
		from = resp.Request.URL.String()
	} else {
		f, err := os.Open(from)
		if err != nil {
			return nil, "", errors.New("source file is not readable")
		}
		in = f
	}
	defer in.Close()
	b, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return nil, "", errors.New("source connection was interrupted")
	}
	if int64(len(b)) > limit {
		return nil, "", errors.New("source file is too large")
	}
	return b, from, nil
}

// pull follows an HLS playlist until the channel is closed.
func (c *channel) pull(source string) {
	client := &http.Client{}
	next, started, broken := 0, false, false
	media := source
	wait := time.Second
	failures := 0
	for {
		target, err := func() (time.Duration, error) {
			raw, at, err := c.load(client, media, 1<<20)
			if err != nil {
				return 0, err
			}
			list, variant, target, err := parsePlaylist(string(raw))
			if err != nil {
				return 0, err
			}
			if variant != "" {
				if media != source {
					return 0, errors.New("source playlist is nested too deeply")
				}
				media, err = resolve(at, variant)
				return 0, err
			}
			if len(list) == 0 {
				return target, nil
			}
			last := list[len(list)-1].sequence
			if !started || last+1 < next {
				// First round, or the encoder started again.
				broken = broken || started
				next = max(list[0].sequence, last-2)
				started = true
			} else if list[0].sequence > next {
				broken = true
				next = list[0].sequence
			}
			for _, v := range list {
				if v.sequence < next {
					continue
				}
				if v.duration == 0 {
					return 0, errors.New("source playlist has a segment without duration")
				}
				where, err := resolve(at, v.uri)
				if err != nil {
					return 0, err
				}
				b, _, err := c.load(client, where, maxSegment)
				if err != nil {
					return 0, err
				}
				if err := c.push(b, v.duration, broken || v.cut); err != nil {
					// Skip it, otherwise the channel hangs here forever.
					next, broken = v.sequence+1, true
					return 0, err
				}
				next, broken = v.sequence+1, false
			}
			return target, nil
		}()
		if err != nil {
			c.fail(err)
			failures++
			wait = min(time.Duration(failures)*time.Second, 10*time.Second)
			if failures%5 == 0 {
				media = source // the variant address may have expired
			}
		} else {
			failures = 0
			wait = min(max(target/2, 300*time.Millisecond), 3*time.Second)
		}
		select {
		case <-c.ctx.Done():
			client.CloseIdleConnections()
			return
		case <-time.After(wait):
		}
	}
}
