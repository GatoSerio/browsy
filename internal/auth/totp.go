package auth

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

type TOTPSetup struct {
	Secret string `json:"secret"`
	URL    string `json:"url"`
	QRPNG  string `json:"qrPng"` // data: URL
}

func NewTOTP(username string) (*TOTPSetup, error) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Browsy", AccountName: username})
	if err != nil {
		return nil, err
	}
	img, err := key.Image(240, 240)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return &TOTPSetup{
		Secret: key.Secret(),
		URL:    key.URL(),
		QRPNG:  "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()),
	}, nil
}

var totpOpts = totp.ValidateOpts{Period: 30, Skew: 0, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}

// ValidTOTP accepts the current code and one step either side (clock drift).
func ValidTOTP(secret, code string) bool {
	_, ok := TOTPStep(secret, code)
	return ok
}

// TOTPStep checks a code like ValidTOTP and returns the time step it
// belongs to, so that a code can be refused once it has been used.
func TOTPStep(secret, code string) (int64, bool) {
	now := time.Now()
	step := now.Unix() / 30
	for _, d := range []int64{0, -1, 1} {
		at := time.Unix((step+d)*30, 0)
		if ok, _ := totp.ValidateCustom(code, secret, at, totpOpts); ok {
			return step + d, true
		}
	}
	return 0, false
}
