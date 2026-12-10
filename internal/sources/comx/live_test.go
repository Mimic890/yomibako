package comx

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Mimic890/yomibako/internal/source"
)

// The gate is solved without a browser: the client posts a proof of work, keeps the trust cookies
// and gets to the site itself. Only with YOMIBAKO_LIVE=1.
func TestLiveGateSolvesWithoutBrowser(t *testing.T) {
	if os.Getenv("YOMIBAKO_LIVE") == "" {
		t.Skip("set YOMIBAKO_LIVE=1 to hit com-x.life")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	client := NewClient()
	var saved string
	client.SaveCookies = func(header string) { saved = header }

	started := time.Now()
	// The gate sits in front of the site root; the title page itself answers 401 until a session
	// exists, which is why the root is the one to ask.
	_, err := client.get(ctx, client.Base+"/")
	if err == nil {
		t.Fatalf("no cookies but the site answered with a page")
	}
	// Without a session the site shows its login form: the gate is open, the account is not.
	if !errors.Is(err, source.ErrCredentials) {
		t.Fatalf("error is %v, want a credentials error", err)
	}
	if strings.Contains(err.Error(), "проверку браузера") {
		t.Fatalf("the gate is still closed: %v", err)
	}
	if !strings.Contains(client.Cookies(), "__guard_trust") {
		t.Fatalf("no trust cookie was kept: %q", client.Cookies())
	}
	if !strings.Contains(saved, "__guard_trust") {
		t.Fatalf("the trust cookie was not handed over for saving: %q", saved)
	}
	t.Logf("gate solved in %s, cookies: %d bytes", time.Since(started).Round(time.Millisecond), len(saved))
}
