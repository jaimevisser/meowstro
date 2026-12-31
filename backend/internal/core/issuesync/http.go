package issuesync

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// gitStatusError is a non-2xx answer of the host. Its text never contains the token.
type gitStatusError struct {
	Status int
	Host   string
}

func (e *gitStatusError) Error() string {
	return "the git host " + e.Host + " answered " + http.StatusText(e.Status) + " (" + itoa(e.Status) + ")"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// get is a GET against the host's REST API that keeps the status line and headers (ETag, 304). ifNoneMatch may be
// empty. A 304 returns (304, header, nil, nil); any other non-2xx status is a *gitStatusError; transport errors are
// plain errors without URL or token.
func (s *Service) get(ctx context.Context, kind, host, token, path, ifNoneMatch string) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.d.APIBase(kind, host)+path, nil)
	if err != nil {
		return 0, nil, nil, badf("invalid host %q", host)
	}
	if kind == "gitlab" {
		req.Header.Set("PRIVATE-TOKEN", token)
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := s.d.Client.Do(req)
	if err != nil {
		return 0, nil, nil, badf("could not reach %s: %v", host, errNoURL(err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusNotModified {
		return 304, resp.Header, nil, nil
	}
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, resp.Header, data, &gitStatusError{Status: resp.StatusCode, Host: host}
	}
	return resp.StatusCode, resp.Header, data, nil
}

func errNoURL(err error) error {
	if ue, ok := err.(*url.Error); ok {
		return ue.Err
	}
	return err
}

func statusOf(err error) int {
	if e, ok := err.(*gitStatusError); ok {
		return e.Status
	}
	return 0
}

func cleanLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}
