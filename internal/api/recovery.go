package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/http"
)

// Recovery codes: ten, each of which logs in once in place of the second
// factor, for when the phone is lost. They have 80 bits, like the setup code,
// so a plain hash is enough to keep them. The password is asked for too, and
// wrong codes count toward the same limits as wrong passwords.

const recoveryCodes = 10

// recoveryLen is how long a code is once normSetupCode has tidied it. A code
// from an authenticator app has six digits, so the two can't be mixed up.
const recoveryLen = 16

func hashRecovery(userID int64, code string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "recovery|%d|%s", userID, normSetupCode(code)))
	return hex.EncodeToString(sum[:])
}

// newRecoveryCodes makes the codes to show, once, and the hashes to keep.
func newRecoveryCodes(userID int64) (codes, hashes []string) {
	for range recoveryCodes {
		c := newSetupCode()
		codes = append(codes, c)
		hashes = append(hashes, hashRecovery(userID, c))
	}
	return codes, hashes
}

// keepRecoveryCodes replaces the account's codes.
func keepRecoveryCodes(tx *sql.Tx, userID int64, hashes []string) error {
	if _, err := tx.Exec(`DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.Exec(`INSERT INTO recovery_codes(user_id, code_hash) VALUES (?, ?)`, userID, h); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) recoveryLeft(ctx context.Context, userID int64) (n int, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// useRecoveryCode spends a code: of two logins with the same one, one gets in.
func (s *Server) useRecoveryCode(userID int64, code string) bool {
	if len(normSetupCode(code)) != recoveryLen {
		return false
	}
	res, err := s.DB.Exec(`DELETE FROM recovery_codes WHERE user_id = ? AND code_hash = ?`, userID, hashRecovery(userID, code))
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// GET /api/me/recovery-codes: how many are left.
func (s *Server) recoveryCodesLeft(w http.ResponseWriter, r *http.Request) {
	n, err := s.recoveryLeft(r.Context(), userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"left": n})
}

// POST /api/me/recovery-codes: new ones, which end those from before.
func (s *Server) recoveryCodesNew(w http.ResponseWriter, r *http.Request) {
	if !s.requireConfirmed(w, r) {
		return
	}
	u := userFrom(r)
	var has bool
	if err := s.DB.QueryRowContext(r.Context(), `SELECT `+hasFactor("u")+` FROM users u WHERE u.id = ?`, u.ID).Scan(&has); err != nil {
		failErr(w, err)
		return
	}
	if !has {
		fail(w, http.StatusBadRequest, "add a passkey or turn on two-step login first")
		return
	}
	codes, hashes := newRecoveryCodes(u.ID)
	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failErr(w, err)
		return
	}
	defer tx.Rollback()
	if err := keepRecoveryCodes(tx, u.ID, hashes); err != nil {
		failErr(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "recovery_codes_made", "", "", nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"codes": codes})
}

// hasFactor is the SQL condition for an account with a second factor: an
// authenticator app or a passkey. a is the users table alias.
func hasFactor(a string) string {
	return `(COALESCE(` + a + `.totp_secret, '') != '' OR EXISTS (SELECT 1 FROM passkeys k WHERE k.user_id = ` + a + `.id))`
}
