// Package comx reads comics, manga and manhwa from com-x.life. The site runs on DLE with a
// JavaScript gate in front of it: every page is either the real document or a challenge that has to
// be solved before the document appears. The challenge is a proof of work, so it is solved here,
// without a browser; the site itself still wants a logged-in session, and that comes from the
// cookies of a browser.
package comx

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Mimic890/yomibako/internal/imgutil"
	"github.com/Mimic890/yomibako/internal/source"
)

// ErrGuard is returned when the gate is still closed after a solve: the message the user reads and
// the marker the callers match are separate, so the text does not repeat itself.
var ErrGuard error = &source.CredentialsError{
	Msg: "com-x: сайт не пустил после проверки браузера - положи свежие куки с com-x.life в папку cookies/",
}

// errLogin is what the site says once the gate is open but nobody is logged in.
var errLogin error = &source.CredentialsError{
	Msg: "com-x: сайт просит войти - нужна сессия аккаунта: войди на com-x.life в браузере и положи куки в cookies/",
}

// errTurnstile is the one part of the gate a plain client cannot pass.
var errTurnstile error = &source.CredentialsError{
	Msg: "com-x: сайт требует проверку Cloudflare Turnstile - положи свежие куки с com-x.life в папку cookies/",
}

// Client talks to com-x.life.
type Client struct {
	Base      string
	UserAgent string
	Interval  time.Duration
	HTTP      *http.Client

	// SaveCookies stores cookies the client earns itself. Without it a trust cookie would die with
	// the process and every run would solve the gate again.
	SaveCookies func(header string)

	cookieMu sync.RWMutex
	cookies  string

	mu   sync.Mutex
	last time.Time

	gate  guardState
	pages *http.Client
}

// desktopAgent is the browser the site lets through. It answers 404 to the gate's own endpoint when
// the user agent names Linux, so the plain scraping agent is the one thing that must not be used
// here; a Windows Chrome is what the cookies the user brings come from anyway.
const desktopAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// NewClient returns a client with the public defaults.
func NewClient() *Client {
	client := &Client{
		Base:      "https://com-x.life",
		UserAgent: desktopAgent,
		Interval:  800 * time.Millisecond,
		HTTP:      imgutil.Client(),
	}
	// Pages are followed by hand, images are not: an image URL that redirects is left to the client.
	transport := client.HTTP.Transport.(*http.Transport).Clone()
	// The gate's endpoint answers 404 over HTTP/2 and works over HTTP/1.1, so pages stay on the
	// older protocol - including the ALPN offer, otherwise the server picks h2 and the client reads
	// frames as a plain response.
	transport.ForceAttemptHTTP2 = false
	tlsConfig := transport.TLSClientConfig
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	}
	tlsConfig = tlsConfig.Clone()
	tlsConfig.NextProtos = []string{"http/1.1"}
	transport.TLSClientConfig = tlsConfig
	client.pages = &http.Client{
		Timeout:   client.HTTP.Timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client
}

// SetCookies replaces the Cookie header sent with every request.
func (c *Client) SetCookies(value string) {
	c.cookieMu.Lock()
	c.cookies = value
	c.cookieMu.Unlock()
}

// Cookies is the header the client sends right now, trust cookies included.
func (c *Client) Cookies() string {
	c.cookieMu.RLock()
	defer c.cookieMu.RUnlock()
	return c.cookies
}

func (c *Client) wait() {
	if c.Interval <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elapsed := time.Since(c.last); elapsed < c.Interval {
		time.Sleep(c.Interval - elapsed)
	}
	c.last = time.Now()
}

// get fetches a page, solves the gate when it turns up, and asks once more.
func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		body, status, err := c.fetch(ctx, rawURL)
		if err != nil {
			return nil, fmt.Errorf("com-x: %w", err)
		}
		switch {
		case status == http.StatusOK && !isChallenge(body):
			if isLoginPage(body) {
				return nil, errLogin
			}
			return body, nil
		case status == http.StatusUnauthorized:
			return nil, errLogin
		case status == http.StatusForbidden, status == http.StatusNotFound, isChallenge(body):
			// The gate answers 404 with its challenge page, and 403 once it stops trusting the IP.
			if attempt >= 2 {
				return nil, ErrGuard
			}
			if err := c.solveGate(ctx); err != nil {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("com-x: HTTP %d на %s", status, rawURL)
		}
	}
}

// fetch is one page request with the headers a browser would send.
func (c *Client) fetch(ctx context.Context, rawURL string) ([]byte, int, error) {
	c.wait()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("User-Agent", c.UserAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	request.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.8")
	request.Header.Set("Referer", c.Base+"/")
	if cookie := c.Cookies(); cookie != "" {
		request.Header.Set("Cookie", cookie)
	}

	body, status, _, err := c.do(request)
	return body, status, err
}

// post sends the gate's answer with the headers that mark it as coming from its own page.
func (c *Client) post(ctx context.Context, rawURL, form string) ([]byte, []*http.Cookie, error) {
	c.wait()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(form))
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("User-Agent", c.UserAgent)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Referer", c.Base+"/_c")
	request.Header.Set("Origin", c.Base)
	request.Header.Set("Accept", "*/*")
	if cookie := c.Cookies(); cookie != "" {
		request.Header.Set("Cookie", cookie)
	}

	body, _, fresh, err := c.do(request)
	return body, fresh, err
}

// do follows redirects by hand. The gate hands its session cookie out on the redirect into the
// challenge page, so the intermediate responses have to be read; the final one alone never carries
// it, and the answer to the proof of work is refused without it.
func (c *Client) do(request *http.Request) ([]byte, int, []*http.Cookie, error) {
	fresh := make([]*http.Cookie, 0, 4)
	for hop := 0; hop < 6; hop++ {
		response, err := c.pages.Do(request)
		if err != nil {
			return nil, 0, fresh, err
		}
		fresh = append(fresh, response.Cookies()...)
		c.absorb(response.Cookies())

		location := response.Header.Get("Location")
		if response.StatusCode >= 300 && response.StatusCode < 400 && location != "" {
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()
			next, err := request.URL.Parse(location)
			if err != nil {
				return nil, response.StatusCode, fresh, err
			}
			request = request.Clone(request.Context())
			request.URL = next
			request.Method = http.MethodGet
			request.Body = nil
			request.GetBody = nil
			request.Header.Del("Content-Type")
			continue
		}

		body, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
		response.Body.Close()
		if err != nil {
			return nil, response.StatusCode, fresh, err
		}
		return body, response.StatusCode, fresh, nil
	}
	return nil, 0, fresh, fmt.Errorf("com-x: слишком много перенаправлений")
}

// isChallenge recognises the gate: it is a small page with a proof-of-work script and no content.
func isChallenge(body []byte) bool {
	if len(body) > 40000 {
		return false
	}
	text := string(body)
	return strings.Contains(text, "__guard_trust") ||
		strings.Contains(text, "Для доступа к сайту необходимо включить JavaScript") ||
		strings.Contains(text, "pow_nonce")
}

// isLoginPage recognises the site's own login form: the gate is passed, the session is not. The
// form is `do=login` and a password field; a title page may carry a login link, so the marker is
// the form itself, not the word.
func isLoginPage(body []byte) bool {
	text := string(body)
	return strings.Contains(text, `name="login_name"`) ||
		(strings.Contains(text, "do=login") && strings.Contains(text, "Войти паролем"))
}

// FetchImage downloads a page image.
func (c *Client) FetchImage(ctx context.Context, rawURL string) (source.Image, error) {
	return imgutil.Fetch(ctx, c.HTTP, rawURL, c.Base+"/")
}
