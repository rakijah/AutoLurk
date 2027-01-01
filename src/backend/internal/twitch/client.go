// Package twitch talks to Twitch: GQL, login, stream requests and spade events.
package twitch

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/time/rate"
)

// RequestTimeout limits each request attempt.
const RequestTimeout = 10 * time.Second

const (
	gqlURL          = "https://gql.twitch.tv/gql"
	maxEmptyRetries = 5
)

var (
	retryErrors   = []string{"service error", "PersistedQueryNotFound"}
	timeoutErrors = []string{"service timeout", "request cancelled", "service unavailable", "context deadline exceeded"}
)

// ErrRequestInvalid means a request was given up on because its result would come too late.
var ErrRequestInvalid = errors.New("the request has expired")

// GQLError is an error Twitch reported for a GQL request.
type GQLError struct{ Message string }

func (e *GQLError) Error() string { return e.Message }

func gqlErrorf(format string, args ...any) error {
	return &GQLError{Message: fmt.Sprintf(format, args...)}
}

// Response is a response with its body read.
type Response struct {
	Status int
	Body   []byte
}

// Client makes the requests of one Twitch account. It is safe for concurrent use.
type Client struct {
	Info      ClientInfo
	Auth      *Auth
	userAgent string
	jar       *cookiejar.Jar
	http      *http.Client
	anon      *http.Client
	anonAgent string
	limiter   *rate.Limiter
	slots     chan struct{}
	print     func(string)
}

func newTransport() *http.Transport {
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		MaxConnsPerHost:       50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   RequestTimeout,
		ExpectContinueTimeout: time.Second,
	}
}

// NewClient creates a client for an account whose login is kept in session.
func NewClient(info ClientInfo, login *Login, session *SessionStore, print func(string)) *Client {
	jar, _ := cookiejar.New(nil)
	c := &Client{
		Info:      info,
		userAgent: info.randomUserAgent(),
		jar:       jar,
		http:      &http.Client{Transport: newTransport(), Jar: jar},
		anon:      &http.Client{Transport: newTransport(), Timeout: RequestTimeout},
		anonAgent: Web.randomUserAgent(),
		limiter:   rate.NewLimiter(5, 1),
		slots:     make(chan struct{}, 5),
		print:     print,
	}
	c.Auth = newAuth(c, login, session, print)
	return c
}

// UserAgent is the user agent of authenticated requests.
func (c *Client) UserAgent() string { return c.userAgent }

// Close ends the login timer and releases idle connections.
func (c *Client) Close() {
	c.Auth.close()
	c.http.CloseIdleConnections()
	c.anon.CloseIdleConnections()
}

// Backoff returns base^steps seconds with 10% variance either way, at most maxSeconds, and counts the
// step unless the maximum was reached.
func Backoff(maxSeconds, base float64, steps *int) time.Duration {
	factor := 0.9 + rand.Float64()*0.2
	value := math.Pow(base, float64(*steps)) * factor
	if value > maxSeconds {
		return seconds(maxSeconds)
	}
	*steps++
	return seconds(value)
}

type backoff struct {
	max, base float64
	steps     int
}

func newBackoff(maxSeconds, base float64) *backoff { return &backoff{max: maxSeconds, base: base} }

func (b *backoff) next() time.Duration { return Backoff(b.max, b.base, &b.steps) }

func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Send sends an authenticated-client request until Twitch answers below 500, waiting longer
// after each failure. A non-zero invalidateAfter gives up once the answer would come too late.
func (c *Client) Send(ctx context.Context, build func() (*http.Request, error), invalidateAfter time.Time) (*Response, error) {
	b := newBackoff(3*60, 2)
	for {
		delay := b.next()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !invalidateAfter.IsZero() && !time.Now().Before(invalidateAfter.Add(-RequestTimeout)) {
			return nil, ErrRequestInvalid
		}
		req, err := build()
		if err != nil {
			return nil, err
		}
		resp, err := c.attempt(ctx, req)
		switch {
		case err == nil && resp.Status < 500:
			return resp, nil
		case err == nil:
			c.print(fmt.Sprintf("Twitch is down, retrying in %.0f seconds...", delay.Seconds()))
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case isCertError(err):
			return nil, err
		case b.steps > 1:
			c.print(fmt.Sprintf("Cannot connect to Twitch, retrying in %.0f seconds... (%s)", delay.Seconds(), req.URL))
		}
		if err := sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

func isCertError(err error) bool {
	_, ok := errors.AsType[*tls.CertificateVerificationError](err)
	return ok
}

// attempt sends one request, allowing RequestTimeout for the headers and again for the body.
func (c *Client) attempt(ctx context.Context, req *http.Request) (*Response, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := time.AfterFunc(RequestTimeout, cancel)
	defer timer.Stop()
	req = req.WithContext(ctx)
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	timer.Reset(RequestTimeout)
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &Response{Status: resp.StatusCode, Body: body}, nil
}

// Try sends an authenticated-client request once.
func (c *Client) Try(ctx context.Context, method, rawURL string, closeAfter bool) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Close = closeAfter
	return c.attempt(ctx, req)
}

func (c *Client) anonRequest(ctx context.Context, method, rawURL string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.anonAgent)
	req.Header.Set("Client-Id", Web.ID)
	return req, nil
}

// WebFind reads a page as the web site requests it, without the login, until re matches.
// It returns the submatches, or nil if the page doesn't match.
func (c *Client) WebFind(ctx context.Context, rawURL string, re *regexp.Regexp) ([]string, error) {
	const overlap = 1024
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	req, err := c.anonRequest(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.anon.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s answered %d", rawURL, resp.StatusCode)
	}
	buf := make([]byte, 16384)
	var text []byte
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			text = append(text[max(0, len(text)-overlap):], buf[:n]...)
			if m := re.FindSubmatch(text); m != nil {
				out := make([]string, len(m))
				for i, s := range m {
					out[i] = string(s)
				}
				return out, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// WebGzip reads a gzip file as the web site requests it, without the login. It fails if there are more than limit bytes
// in it.
func (c *Client) WebGzip(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	req, err := c.anonRequest(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	// Otherwise the transport may unpack the file already.
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := c.anon.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s answered %d", rawURL, resp.StatusCode)
	}
	file, err := gzip.NewReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rawURL, err)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rawURL, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is too large", rawURL)
	}
	return data, nil
}

// WebPostForm posts a form as the web site does, without the login.
func (c *Client) WebPostForm(ctx context.Context, rawURL string, form url.Values) (int, error) {
	req, err := c.anonRequest(ctx, http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.anon.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp.StatusCode, nil
}

func (c *Client) acquire(ctx context.Context) (func(), error) {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := c.limiter.Wait(ctx); err != nil {
		<-c.slots
		return nil, err
	}
	return func() { <-c.slots }, nil
}

func payload(ops []Op) ([]byte, error) {
	list := make([]opPayload, len(ops))
	for i, op := range ops {
		list[i] = op.payload()
	}
	return json.Marshal(list)
}

// AnonymousGQL sends operations without the login, once. It returns the response of each
// operation, which callers read with Data.
func (c *Client) AnonymousGQL(ctx context.Context, ops ...Op) ([]jsontext.Value, error) {
	if len(ops) == 0 {
		return nil, nil
	}
	body, err := payload(ops)
	if err != nil {
		return nil, err
	}
	release, err := c.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	req, err := c.anonRequest(ctx, http.MethodPost, gqlURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.anon.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, gqlErrorf("Anonymous GQL request failed (%d)", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var items []jsontext.Value
	if err := json.Unmarshal(data, &items); err != nil || len(items) != len(ops) {
		return nil, gqlErrorf("Invalid anonymous GQL response")
	}
	return items, nil
}

type gqlErrorItem struct {
	Message *string `json:"message"`
	Path    []any   `json:"path"`
}

type gqlItem struct {
	Data    jsontext.Value `json:"data"`
	Errors  []gqlErrorItem `json:"errors"`
	Error   jsontext.Value `json:"error"`
	Message jsontext.Value `json:"message"`
}

func isNull(v jsontext.Value) bool { return len(v) == 0 || string(v) == "null" }

// GQL sends operations with the login. It returns the data of each operation, retrying
// errors Twitch reports for overload and ignoring fields with a "server error".
func (c *Client) GQL(ctx context.Context, ops ...Op) ([]jsontext.Value, error) {
	if len(ops) == 0 {
		return nil, nil
	}
	body, err := payload(ops)
	if err != nil {
		return nil, err
	}
	b := newBackoff(60, 2)
	singleRetry := true
	emptyRetries := 0
	for {
		delay := b.next()
		items, err := c.gqlAttempt(ctx, body)
		if err != nil {
			if errors.Is(err, errUnauthorized) {
				continue
			}
			if ctx.Err() != nil || !errors.Is(err, errUnreadable) {
				return nil, err
			}
			if b.steps > 1 {
				c.print(fmt.Sprintf("Cannot read Twitch response, retrying in %.0f seconds...", delay.Seconds()))
			}
			if err := sleep(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}
		retry := false
	items:
		for i := range items {
			item := &items[i]
			switch {
			case len(item.Errors) > 0:
				handled := false
				for _, e := range item.Errors {
					if e.Message == nil {
						continue
					}
					msg := *e.Message
					if singleRetry && slices.Contains(retryErrors, msg) {
						singleRetry = false
						delay = max(delay, 5*time.Second)
						retry, handled = true, true
						break
					}
					if msg == "server error" {
						item.Data = nullifyPath(item.Data, e.Path)
						handled = true
						break
					}
					if slices.Contains(timeoutErrors, msg) {
						retry, handled = true, true
						break
					}
				}
				if !handled {
					text, _ := json.Marshal(item.Errors)
					return nil, &GQLError{Message: string(text)}
				}
			case !isNull(item.Error):
				return nil, gqlErrorf("%s: %s", item.Error, item.Message)
			case string(bytes.TrimSpace(item.Data)) == "{}":
				emptyRetries++
				if emptyRetries > maxEmptyRetries {
					return nil, gqlErrorf("Empty GQL response data")
				}
				retry = true
			}
			if retry {
				break items
			}
		}
		if !retry {
			out := make([]jsontext.Value, len(items))
			for i, item := range items {
				out[i] = item.Data
			}
			return out, nil
		}
		if err := sleep(ctx, delay); err != nil {
			return nil, err
		}
	}
}

var (
	errUnauthorized = errors.New("unauthorized")
	errUnreadable   = errors.New("unreadable response")
)

func (c *Client) gqlAttempt(ctx context.Context, body []byte) ([]gqlItem, error) {
	if err := c.Auth.Validate(ctx); err != nil {
		return nil, err
	}
	release, err := c.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	resp, err := c.Send(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, gqlURL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		c.Auth.applyHeaders(req, true)
		return req, nil
	}, time.Time{})
	if err != nil {
		return nil, err
	}
	if resp.Status == http.StatusUnauthorized {
		c.Auth.Expire("Login rejected by Twitch")
		return nil, errUnauthorized
	}
	data := bytes.TrimSpace(resp.Body)
	if len(data) == 0 {
		return nil, gqlErrorf("Empty GQL response")
	}
	var items []gqlItem
	if data[0] == '[' {
		err = json.Unmarshal(data, &items)
	} else {
		items = make([]gqlItem, 1)
		err = json.Unmarshal(data, &items[0])
	}
	if err != nil {
		return nil, gqlErrorf("Invalid GQL response (%d)", resp.Status)
	}
	return items, nil
}

// nullifyPath sets the field at path in data to null.
func nullifyPath(data jsontext.Value, path []any) jsontext.Value {
	if isNull(data) || len(path) == 0 {
		return data
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return data
	}
	node := root
	for _, key := range path[:len(path)-1] {
		node = index(node, key)
		if node == nil {
			return data
		}
	}
	switch n := node.(type) {
	case map[string]any:
		if k, ok := path[len(path)-1].(string); ok {
			n[k] = nil
		}
	case []any:
		if i, ok := path[len(path)-1].(float64); ok && int(i) >= 0 && int(i) < len(n) {
			n[int(i)] = nil
		}
	}
	out, err := json.Marshal(root)
	if err != nil {
		return data
	}
	return out
}

func index(node, key any) any {
	switch n := node.(type) {
	case map[string]any:
		if k, ok := key.(string); ok {
			return n[k]
		}
	case []any:
		if i, ok := key.(float64); ok && int(i) >= 0 && int(i) < len(n) {
			return n[int(i)]
		}
	}
	return nil
}

// Data reads the "data" field of an anonymous GQL response into T.
func Data[T any](response jsontext.Value) (T, bool) {
	var r struct {
		Data *T `json:"data"`
	}
	if err := json.Unmarshal(response, &r); err != nil || r.Data == nil {
		var zero T
		return zero, false
	}
	return *r.Data, true
}

// Decode reads GQL data into T.
func Decode[T any](data jsontext.Value) (T, bool) {
	var v T
	if isNull(data) {
		return v, false
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return v, false
	}
	return v, true
}
