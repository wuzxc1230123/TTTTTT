package newapi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// What differs between new-api builds, each read the way the build answers
// it: a site on an older build takes the first form, one on a newer build the
// other. An answer that says "not here" (a route the build lacks) is not the
// site failing and is not counted against the pool's circuit breaker.

// passwordAAD is the label of the key wrap and the prefix of the AES-GCM
// associated data in new-api's v2 login envelope (common.DecryptPassword).
const passwordAAD = "password-v2"

// callReading is call for one of the reads below. The breaker still gates the
// request, but an answer that says the build lacks the route is not traced as
// the site failing: on a build without the route every such call would
// otherwise read as an outage.
func (c *Client) callReading(ctx context.Context, method, path string) (envelope, error) {
	entry, blkErr := c.breakerEnter()
	if blkErr != nil {
		return envelope{}, blkErr
	}
	env, err := c.callInner(ctx, callTimeout, method, path, nil)
	if err == nil && !env.Success {
		err = &Rejected{Method: method, Path: path, Message: env.Message, Code: env.Code}
	}
	if entry != nil {
		if !IsStatus(err, http.StatusNotFound) && !IsStatus(err, http.StatusMethodNotAllowed) {
			breakerTrace(entry, err)
		}
		entry.Exit()
	}
	return env, err
}

// loginFields is the body of POST /api/user/login: the password in plain text,
// or — on a build that encrypts login passwords — sealed with the key the site
// publishes for it. Sealing is best effort: a site whose key cannot be read is
// asked with the plain password, exactly as before this read existed.
func (c *Client) loginFields(ctx context.Context) map[string]string {
	plain := map[string]string{"username": c.loginUser, "password": c.loginPass}
	key, err := c.loginEncryptionKey(ctx)
	if err != nil || key == nil {
		return plain
	}
	sealed, err := key.seal(c.loginPass)
	if err != nil {
		return plain
	}
	return map[string]string{"username": c.loginUser, "password_encrypted": sealed, "encryption_key_id": key.kid}
}

// loginKey is the public half of a site's login-password encryption key.
type loginKey struct {
	kid string
	pub *rsa.PublicKey
}

// loginEncryptionKey reads the key a site seals login passwords with (GET
// /api/user/login/encryption-key); nil when the site takes them in plain text,
// which is also what a build without the route answers.
func (c *Client) loginEncryptionKey(ctx context.Context) (*loginKey, error) {
	sctx, cancel := context.WithTimeout(ctx, sessionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, c.base+"/api/user/login/encryption-key", nil)
	if err != nil {
		return nil, err
	}
	// A deployment that serves its console elsewhere answers unknown routes
	// with a redirect to it: that is "no such route" too, not something to follow.
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("new-api encryption key: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode/100 == 3 {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, sessionBodyLimit))
	if err != nil {
		return nil, fmt.Errorf("new-api encryption key: read body: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("new-api encryption key: HTTP %d", resp.StatusCode)
	}
	var env struct {
		Success bool `json:"success"`
		Data    struct {
			Enabled   bool   `json:"enabled"`
			Kid       string `json:"kid"`
			PublicKey string `json:"public_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.Success {
		return nil, errors.New("new-api encryption key: unexpected answer")
	}
	if !env.Data.Enabled {
		return nil, nil
	}
	block, _ := pem.Decode([]byte(env.Data.PublicKey))
	if block == nil || env.Data.Kid == "" {
		return nil, errors.New("new-api encryption key: the site's public key is unreadable")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("new-api encryption key: %w", err)
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("new-api encryption key: the site's key is not RSA")
	}
	return &loginKey{kid: env.Data.Kid, pub: pub}, nil
}

// seal encrypts a login password the way new-api's DecryptPassword reads a v2
// envelope: a fresh AES-256 key wrapped with RSA-OAEP/SHA-256, the password
// sealed with AES-GCM under that key, "password-v2:<kid>" as associated data.
func (k loginKey) seal(password string) (string, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return "", err
	}
	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, k.pub, key, []byte(passwordAAD))
	if err != nil {
		return "", fmt.Errorf("new-api login key: wrap: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, []byte(password), []byte(passwordAAD+":"+k.kid))
	b64 := base64.StdEncoding.EncodeToString
	return "v2." + b64(wrapped) + "." + b64(nonce) + "." + b64(sealed), nil
}

// ErrKeyGuarded is the answer of a build that serves a channel's key only
// against a step-up security proof — a root account proving itself with a
// second factor — which nothing here can produce on the site's behalf.
var ErrKeyGuarded = errors.New("the channel key is guarded by step-up verification")

// ErrNoKeyRoute is the answer of a build that serves a channel's key on no
// route this system can read.
var ErrNoKeyRoute = errors.New("new-api serves this channel's key on no readable route")

// keyRoute asks the route current builds serve a channel's key on: POST
// /api/channel/:id/key, root-only and behind a step-up security proof. Without
// the proof the site refuses with a 403, and that refusal is ErrKeyGuarded;
// a build without the route answers ErrNoKeyRoute.
func (c *Client) keyRoute(ctx context.Context, id int) (string, error) {
	path := fmt.Sprintf("/api/channel/%d/key", id)
	env, err := c.callReading(ctx, http.MethodPost, path)
	if err != nil {
		if IsStatus(err, http.StatusNotFound) || IsStatus(err, http.StatusMethodNotAllowed) {
			return "", ErrNoKeyRoute
		}
		if IsStatus(err, http.StatusForbidden) {
			return "", ErrKeyGuarded
		}
		return "", err
	}
	var data struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return "", fmt.Errorf("new-api POST %s: unexpected data: %w", path, err)
	}
	if strings.TrimSpace(data.Key) == "" {
		return "", ErrNoKeyRoute
	}
	return data.Key, nil
}
