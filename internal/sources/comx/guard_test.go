package comx

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// The gate accepts a nonce whose sha256 starts with two zeroes; the search must find one and the
// answer must be reproducible, or the site throws the whole solve away.
func TestProofOfWorkFindsANonce(t *testing.T) {
	token := "MTUzLjUyLjE0My4xNDZ8MTc5NjkyOTkxMXwyfDY5MDQzOHwyNDQxMjFjOTUxNzRkNzc2Njc5MTI2NmMwMDRjNjVjOA%3D%3D"
	nonce, hash := proofOfWork(token)
	if nonce < 0 {
		t.Fatal("no nonce found within the limit")
	}
	if !strings.HasPrefix(hash, "00") {
		t.Fatalf("hash %q does not start with 00", hash)
	}
	sum := sha256.Sum256([]byte(token + ":" + strconv.Itoa(nonce)))
	if got := hex.EncodeToString(sum[:]); got != hash {
		t.Fatalf("hash %q does not match the nonce %d (%q)", hash, nonce, got)
	}
}

func TestChallengePage(t *testing.T) {
	page := []byte(`<script>var p = {token: "abc", mode: "modern"}; pow_nonce</script>`)
	if !isChallenge(page) {
		t.Fatal("the challenge page was not recognised")
	}
	if isChallenge([]byte(strings.Repeat("x", 50000) + "pow_nonce")) {
		t.Fatal("a big document was taken for a challenge")
	}
}

func TestLoginPage(t *testing.T) {
	form := []byte(`<form action="/index.php?do=login"><input name="login_name"><button>Войти паролем</button></form>`)
	if !isLoginPage(form) {
		t.Fatal("the login form was not recognised")
	}
	title := []byte(`<div class="page__header"><h1>Магия</h1></div><a href="/index.php?do=login">Войти</a>`)
	if isLoginPage(title) {
		t.Fatal("a title page with a login link was taken for the login page")
	}
}

// Cookies the gate hands out must survive next to the ones the user pasted, and a repeated name must
// take the fresh value.
func TestAbsorbKeepsAndReplaces(t *testing.T) {
	client := NewClient()
	client.SetCookies("session=keep; __guard_trust=old")
	var saved string
	client.SaveCookies = func(header string) { saved = header }

	client.absorb([]*http.Cookie{{Name: "__guard_trust", Value: "fresh"}, {Name: "__guard_id", Value: "id"}})
	for _, want := range []string{"session=keep", "__guard_trust=fresh", "__guard_id=id"} {
		if !strings.Contains(client.Cookies(), want) {
			t.Fatalf("cookies %q do not hold %q", client.Cookies(), want)
		}
	}
	if strings.Contains(client.Cookies(), "__guard_trust=old") {
		t.Fatalf("the stale trust cookie survived: %q", client.Cookies())
	}
	if saved != client.Cookies() {
		t.Fatalf("saved %q, client sends %q", saved, client.Cookies())
	}
}
