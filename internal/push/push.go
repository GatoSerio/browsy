// Package push sends notifications to browsers, also with Browsy closed (Web
// Push: RFC 8030, 8291 and 8292). They go through the browser maker's server,
// which can't read them: each is sealed for the one device.
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding

// Key is what Browsy signs with: a browser takes notices only from who holds
// the key it was given.
type Key struct{ private *ecdsa.PrivateKey }

func NewKey() (Key, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	return Key{k}, err
}

// ReadKey reads what String wrote.
func ReadKey(s string) (Key, error) {
	b, err := b64.DecodeString(s)
	if err != nil {
		return Key{}, err
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), b)
	return Key{k}, err
}

func (k Key) String() string {
	b, _ := k.private.Bytes()
	return b64.EncodeToString(b)
}

// Public is what the browser is given.
func (k Key) Public() string {
	b, _ := k.private.PublicKey.Bytes()
	return b64.EncodeToString(b)
}

// Device is a browser that takes notices, as it says itself.
type Device struct {
	Endpoint string
	P256dh   string // its public key
	Auth     string // a secret of its own
}

// ErrGone: the device doesn't take them any more.
var ErrGone = errors.New("the device takes no more notices")

// The servers of the browser makers. A device says where its notices go, and
// Browsy must not be made to knock anywhere else.
var makers = []string{"fcm.googleapis.com", ".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"}

// Allowed tells whether notices may go to that address. Tests have theirs.
var Allowed = func(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(endpoint) > 1000 {
		return false
	}
	for _, m := range makers {
		if u.Hostname() == m || m[0] == '.' && strings.HasSuffix(u.Hostname(), m) {
			return true
		}
	}
	return false
}

// Valid tells whether a device can be sent to.
func (d Device) Valid() bool {
	if !Allowed(d.Endpoint) {
		return false
	}
	_, _, err := d.keys()
	return err == nil
}

func (d Device) keys() (*ecdh.PublicKey, []byte, error) {
	read := func(s string) ([]byte, error) { return b64.DecodeString(strings.TrimRight(s, "=")) }
	p, err := read(d.P256dh)
	if err != nil {
		return nil, nil, err
	}
	auth, err := read(d.Auth)
	if err != nil {
		return nil, nil, err
	}
	if len(auth) != 16 {
		return nil, nil, errors.New("push: wrong secret")
	}
	pub, err := ecdh.P256().NewPublicKey(p)
	return pub, auth, err
}

const maxText = 3000 // they take 4096 bytes, sealed

// seal closes text for the device alone.
func (d Device) seal(text []byte) ([]byte, error) {
	if len(text) > maxText {
		return nil, errors.New("push: too long")
	}
	theirs, auth, err := d.keys()
	if err != nil {
		return nil, err
	}
	mine, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := mine.ECDH(theirs)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return sealWith(text, shared, auth, salt, theirs.Bytes(), mine.PublicKey().Bytes())
}

func sealWith(text, shared, auth, salt, theirs, mine []byte) ([]byte, error) {
	ikm, err := hkdf.Key(sha256.New, shared, auth, "WebPush: info\x00"+string(theirs)+string(mine), 32)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := bytes.NewBuffer(nil)
	out.Write(salt)
	binary.Write(out, binary.BigEndian, uint32(4096))
	out.WriteByte(byte(len(mine)))
	out.Write(mine)
	return g.Seal(out.Bytes(), nonce, append(bytes.Clone(text), 2), nil), nil
}

// token says who is sending, to that server alone and for a day at most.
func (k Key) token(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	head := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": "https://github.com/GatoSerio/browsy"})
	what := head + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(what))
	r, s, err := ecdsa.Sign(rand.Reader, k.private, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return what + "." + b64.EncodeToString(sig), nil
}

var client = &http.Client{
	Timeout:       15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Send gives text to a device. One that is off gets it within a day.
func Send(ctx context.Context, k Key, d Device, text []byte) error {
	if !Allowed(d.Endpoint) {
		return ErrGone
	}
	body, err := d.seal(text)
	if err != nil {
		return err
	}
	token, err := k.token(d.Endpoint, time.Now())
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, "POST", d.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Encoding", "aes128gcm")
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("TTL", "86400")
	r.Header.Set("Authorization", "vapid t="+token+", k="+k.Public())
	res, err := client.Do(r)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) { // its address is a secret of the device's
			err = u.Err
		}
		return fmt.Errorf("push: %w", err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	case res.StatusCode >= 300:
		return fmt.Errorf("push: %s answered %d", r.URL.Hostname(), res.StatusCode)
	}
	return nil
}
