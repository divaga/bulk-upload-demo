package webui

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed static/login.html
var loginHTML []byte

const (
	sessionCookieName = "bulkupload_session"
	sessionTTL        = 24 * time.Hour
)

// auth implements a single-shared-passphrase gate: no usernames, no
// per-user accounts, just "does the browser hold a validly-signed session
// cookie". If Passphrase is empty, auth is disabled entirely (every
// request passes through) -- this keeps existing deployments working
// until AUTH_PASSPHRASE is set, since this feature was bolted on after
// the fact.
type auth struct {
	passphrase string
	secret     []byte // random per-process; invalidates all sessions on restart
}

func newAuth(passphrase string) (*auth, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	return &auth{passphrase: passphrase, secret: secret}, nil
}

func (a *auth) enabled() bool { return a.passphrase != "" }

// checkPassphrase compares via fixed-size digests so the comparison time
// doesn't leak the supplied passphrase's length or content.
func (a *auth) checkPassphrase(supplied string) bool {
	given := sha256.Sum256([]byte(supplied))
	want := sha256.Sum256([]byte(a.passphrase))
	return subtle.ConstantTimeCompare(given[:], want[:]) == 1
}

// makeToken is a self-verifying "<expiry>.<hmac>" string -- no server-side
// session store needed. Restarting the process rotates the secret and
// silently invalidates every outstanding cookie, which is fine for this
// tool's threat model (accidental/casual access, not a hardened login
// system).
func (a *auth) makeToken() string {
	exp := strconv.FormatInt(time.Now().Add(sessionTTL).Unix(), 10)
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(exp))
	sig := hex.EncodeToString(mac.Sum(nil))
	return exp + "." + sig
}

func (a *auth) verifyToken(token string) bool {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, sig := parts[0], parts[1]

	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(exp))
	want := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(sig), []byte(want)) != 1 {
		return false
	}

	expUnix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil {
		return false
	}
	return time.Now().Unix() < expUnix
}

func (a *auth) setCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    a.makeToken(),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
		// No Secure flag: this tool is typically reached over an SSH
		// tunnel or a locked-down security group on plain HTTP, per the
		// README's deployment guidance. Put it behind TLS and add
		// Secure:true yourself if you expose it that way.
	})
}

func (a *auth) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", MaxAge: -1,
	})
}

func (a *auth) isAuthenticated(r *http.Request) bool {
	if !a.enabled() {
		return true
	}
	c, err := r.Cookie(sessionCookieName)
	return err == nil && a.verifyToken(c.Value)
}

// middleware gates every request behind isAuthenticated: API paths get a
// plain 401 JSON body, page loads get redirected to /login.
func (a *auth) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.isAuthenticated(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		http.Redirect(w, r, "/login", http.StatusFound)
	})
}

func (a *auth) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if a.isAuthenticated(r) {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.URL.Query().Get("error") == "1" {
		w.Write([]byte(strings.Replace(string(loginHTML),
			`id="error" style="display:none"`, `id="error"`, 1)))
		return
	}
	w.Write(loginHTML)
}

func (a *auth) handleLoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/login?error=1", http.StatusFound)
		return
	}
	if !a.checkPassphrase(r.FormValue("passphrase")) {
		http.Redirect(w, r, "/login?error=1", http.StatusFound)
		return
	}
	a.setCookie(w)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (a *auth) handleLogout(w http.ResponseWriter, r *http.Request) {
	a.clearCookie(w)
	http.Redirect(w, r, "/login", http.StatusFound)
}
