package push

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"math/big"
	"strings"
	"testing"
	"time"
)

func raw(t *testing.T, s string) []byte {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, section 5.
func TestSeal(t *testing.T) {
	mine, err := ecdh.P256().NewPrivateKey(raw(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := ecdh.P256().NewPublicKey(raw(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"))
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := mine.ECDH(theirs)
	got, err := sealWith([]byte("When I grow up, I want to be a watermelon"), shared, raw(t, "BTBZMqHH6r4Tts7J_aSIgg"), raw(t, "DGv6ra1nlYgDCS1FRnbzlw"), theirs.Bytes(), mine.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if base64.RawURLEncoding.EncodeToString(got) != want {
		t.Fatal("not as the RFC says")
	}
	block, _ := aes.NewCipher(make([]byte, 16))
	if g, _ := cipher.NewGCM(block); g.Overhead() != 16 || bytes.Contains(got, []byte("watermelon")) {
		t.Fatal("not sealed")
	}
}

func TestToken(t *testing.T) {
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	again, err := ReadKey(k.String())
	if err != nil || again.Public() != k.Public() || len(raw(t, k.Public())) != 65 {
		t.Fatal(err, k.Public())
	}
	tok, err := again.token("https://web.push.apple.com/abc", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p := strings.Split(tok, ".")
	sum, sig := sha256.Sum256([]byte(p[0]+"."+p[1])), raw(t, p[2])
	if !ecdsa.Verify(&k.private.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("not signed")
	}
	if c := string(raw(t, p[1])); !strings.Contains(c, `"aud":"https://web.push.apple.com"`) {
		t.Fatal(c)
	}
}

func TestAllowed(t *testing.T) {
	for at, want := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/x":              true,
		"https://updates.push.services.mozilla.com/wpush/v2": true,
		"https://web.push.apple.com/x":                       true,
		"https://db5p.notify.windows.com/w/?token=1":         true,
		"http://fcm.googleapis.com/x":                        false,
		"https://fcm.googleapis.com:8080/x":                  false,
		"https://evilfcm.googleapis.com/x":                   false,
		"https://fcm.googleapis.com@192.168.1.1/x":           false,
		"https://192.168.1.1/x":                              false,
		"https://push.apple.com.example.com/x":               false,
	} {
		if Allowed(at) != want {
			t.Error(at, !want)
		}
	}
	priv, _ := ecdh.P256().GenerateKey(rand.Reader)
	d := Device{"https://fcm.googleapis.com/x", base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(make([]byte, 16))}
	if !d.Valid() {
		t.Error("a good one")
	}
	if d.Auth = "x"; d.Valid() {
		t.Error("a bad one")
	}
}
