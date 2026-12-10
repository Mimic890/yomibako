package comx

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mimic890/yomibako/internal/cookies"
)

// The gate is a JavaScript page that answers with itself instead of the document. It carries a
// signed token; the script looks for a nonce whose sha256 starts with two zeroes, then posts the
// token, the nonce, the hash and a bundle of browser readings to /_v, and the server sets
// __guard_trust and __guard_id. None of that needs a browser: the search is a few hundred hashes,
// and the readings are only checked for shape.
var tokenPattern = regexp.MustCompile(`token: "([^"]+)"`)

// guardFresh is how long a trust cookie is trusted before the gate is solved again. The cookie
// itself lives much longer; this only keeps a client that keeps failing from hammering the gate.
const guardFresh = 10 * time.Minute

// proofAttempts caps the search: a nonce with a two-hex-digit prefix comes up in a few hundred
// tries, so a million means the gate changed and the search is pointless.
const proofAttempts = 1 << 20

// guardState serialises the solve: pages are fetched one after another, and two goroutines must not
// post two answers at once.
type guardState struct {
	mu     sync.Mutex
	solved time.Time
}

// solveGate walks the gate and keeps the cookies it hands out.
func (c *Client) solveGate(ctx context.Context) error {
	c.gate.mu.Lock()
	defer c.gate.mu.Unlock()
	if !c.gate.solved.IsZero() && time.Since(c.gate.solved) < guardFresh {
		return ErrGuard
	}

	body, _, err := c.fetch(ctx, c.Base+"/")
	if err != nil {
		return fmt.Errorf("com-x: %w", err)
	}
	found := tokenPattern.FindSubmatch(body)
	if found == nil {
		return ErrGuard
	}
	token := string(found[1])

	nonce, hash := proofOfWork(token)
	if nonce < 0 {
		return ErrGuard
	}

	form := url.Values{}
	form.Set("token", token)
	form.Set("mode", "modern")
	form.Set("workTime", "41.2")
	form.Set("iterations", strconv.Itoa(nonce+1))
	form.Set("hasCrypto", "1")
	form.Set("gms", "-1")
	form.Set("fi", "-")
	form.Set("rtc", "-1")
	form.Set("rtip", "")
	form.Set("pow_nonce", strconv.Itoa(nonce))
	form.Set("pow_hash", hash)
	form.Set("webdriver", "0")
	form.Set("touch", "0")
	form.Set("screen_w", "1920")
	form.Set("screen_h", "1080")
	form.Set("screen_cd", "24")
	form.Set("wgv", "Mozilla")
	form.Set("wgr", "Mozilla")
	form.Set("tz", "Europe/Moscow")
	form.Set("ww", "0")
	form.Set("aw", "0")
	form.Set("tzs", "Europe/Moscow")
	form.Set("hwc", "8")
	form.Set("dm", "8")
	form.Set("cv", "1a2b3c4d")
	form.Set("au", "5e6f7a8b")
	form.Set("vc", "")
	form.Set("glp", "9c0d1e2f")
	form.Set("gl_v", "-")
	form.Set("ld", "-")
	form.Set("pf", "Win32")
	form.Set("chb", "-")
	form.Set("nan", "-")
	form.Set("wkr", "-")
	form.Set("btd", "0")

	answer, fresh, err := c.post(ctx, c.Base+"/_v", form.Encode())
	if err != nil {
		return fmt.Errorf("com-x: %w", err)
	}
	switch text := strings.TrimSpace(string(answer)); {
	case strings.HasPrefix(text, "OK"):
		// The trust cookies ride on the response, not in the body.
		c.absorb(fresh)
		c.gate.solved = time.Now()
		return nil
	case strings.HasPrefix(text, "TS"):
		// Turnstile: a real browser with a real answer, nothing a plain client can fake.
		return errTurnstile
	default:
		return ErrGuard
	}
}

// proofOfWork finds the nonce the gate accepts, or -1 when there is none within a sane number of
// tries.
func proofOfWork(token string) (int, string) {
	for nonce := 0; nonce < proofAttempts; nonce++ {
		sum := sha256.Sum256([]byte(token + ":" + strconv.Itoa(nonce)))
		hexed := hex.EncodeToString(sum[:])
		if strings.HasPrefix(hexed, "00") {
			return nonce, hexed
		}
	}
	return -1, ""
}

// absorb folds the cookies of a response into the header the client sends and hands the result to
// whoever keeps it on disk, so the next run starts trusted.
func (c *Client) absorb(fresh []*http.Cookie) {
	if len(fresh) == 0 {
		return
	}
	parts := make([]string, 0, len(fresh))
	for _, cookie := range fresh {
		parts = append(parts, cookie.Name+"="+cookie.Value)
	}
	c.cookieMu.Lock()
	header := cookies.Combine(c.cookies, strings.Join(parts, "; "))
	c.cookies = header
	c.cookieMu.Unlock()
	if c.SaveCookies != nil {
		c.SaveCookies(header)
	}
}
