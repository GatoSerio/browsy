// Package notify sends alerts to the owner's phone or inbox: ntfy, Telegram
// or email. Settings live in the database and are edited on the Admin page.
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Settings struct {
	NtfyURL   string `json:"ntfyUrl"`   // e.g. https://ntfy.sh/my-secret-topic
	NtfyToken string `json:"ntfyToken"` // optional access token

	TelegramToken string `json:"telegramToken"`
	TelegramChat  string `json:"telegramChat"`

	SMTPHost string `json:"smtpHost"`
	SMTPPort int    `json:"smtpPort"` // 587 (STARTTLS) or 465 (TLS)
	SMTPUser string `json:"smtpUser"`
	SMTPPass string `json:"smtpPass"`
	MailFrom string `json:"mailFrom"`
	MailTo   string `json:"mailTo"`

	TempWarn  int `json:"tempWarn"`  // °C; disks at or above this warn
	UsageWarn int `json:"usageWarn"` // % full that warns
	UsageCrit int `json:"usageCrit"` // % full that is critical
}

// Secret fields: never sent back to the browser.
var secretFields = []string{"ntfyToken", "telegramToken", "smtpPass"}

func Defaults() Settings { return Settings{SMTPPort: 587, TempWarn: 55, UsageWarn: 90, UsageCrit: 97} }

func (s Settings) Channels() []string {
	var c []string
	if s.NtfyURL != "" {
		c = append(c, "ntfy")
	}
	if s.TelegramToken != "" && s.TelegramChat != "" {
		c = append(c, "telegram")
	}
	if s.SMTPHost != "" && s.MailTo != "" {
		c = append(c, "email")
	}
	return c
}

const settingsKey = "alerts"

type Notifier struct {
	DB     *sql.DB
	Client *http.Client
}

func New(db *sql.DB) *Notifier {
	return &Notifier{DB: db, Client: &http.Client{Timeout: 20 * time.Second}}
}

func (n *Notifier) Load(ctx context.Context) Settings {
	s := Defaults()
	var raw string
	if err := n.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&raw); err == nil {
		json.Unmarshal([]byte(raw), &s)
	}
	return s
}

func (n *Notifier) Save(ctx context.Context, s Settings) error {
	b, _ := json.Marshal(s)
	_, err := n.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, settingsKey, string(b))
	return err
}

// Public returns the settings as a map for the browser: secrets are replaced
// by whether they are set.
func Public(s Settings) map[string]any {
	b, _ := json.Marshal(s)
	m := map[string]any{}
	json.Unmarshal(b, &m)
	for _, f := range secretFields {
		m[f+"Set"] = m[f] != ""
		delete(m, f)
	}
	m["channels"] = s.Channels()
	return m
}

// Merge applies an update from the browser: a secret left empty keeps its
// current value; "-" clears it.
func Merge(cur Settings, upd Settings) Settings {
	keep := func(newV, oldV string) string {
		switch newV {
		case "":
			return oldV
		case "-":
			return ""
		}
		return newV
	}
	upd.NtfyToken = keep(upd.NtfyToken, cur.NtfyToken)
	upd.TelegramToken = keep(upd.TelegramToken, cur.TelegramToken)
	upd.SMTPPass = keep(upd.SMTPPass, cur.SMTPPass)
	d := Defaults()
	if upd.SMTPPort == 0 {
		upd.SMTPPort = d.SMTPPort
	}
	if upd.TempWarn <= 0 {
		upd.TempWarn = d.TempWarn
	}
	if upd.UsageWarn <= 0 || upd.UsageWarn > 100 {
		upd.UsageWarn = d.UsageWarn
	}
	if upd.UsageCrit <= 0 || upd.UsageCrit > 100 {
		upd.UsageCrit = d.UsageCrit
	}
	return upd
}

// Message is one alert. Level 2 is urgent.
type Message struct {
	Title string
	Body  string
	Level int
}

// Send delivers to every configured channel and reports the ones that failed.
func (n *Notifier) Send(ctx context.Context, m Message) error {
	s := n.Load(ctx)
	return n.SendWith(ctx, s, m)
}

func (n *Notifier) SendWith(ctx context.Context, s Settings, m Message) error {
	var errs []error
	if s.NtfyURL != "" {
		if err := n.ntfy(ctx, s, m); err != nil {
			errs = append(errs, fmt.Errorf("ntfy: %w", err))
		}
	}
	if s.TelegramToken != "" && s.TelegramChat != "" {
		if err := n.telegram(ctx, s, m); err != nil {
			errs = append(errs, fmt.Errorf("telegram: %w", err))
		}
	}
	if s.SMTPHost != "" && s.MailTo != "" {
		if err := sendMail(s, m); err != nil {
			errs = append(errs, fmt.Errorf("email: %w", err))
		}
	}
	return errors.Join(errs...)
}

func (n *Notifier) ntfy(ctx context.Context, s Settings, m Message) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.NtfyURL, strings.NewReader(m.Body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", headerSafe(m.Title))
	req.Header.Set("Priority", [...]string{"default", "high", "urgent"}[clamp(m.Level)])
	req.Header.Set("Tags", [...]string{"white_check_mark", "warning", "rotating_light"}[clamp(m.Level)])
	if s.NtfyToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.NtfyToken)
	}
	return n.do(req)
}

func (n *Notifier) telegram(ctx context.Context, s Settings, m Message) error {
	body, _ := json.Marshal(map[string]any{"chat_id": s.TelegramChat, "text": m.Title + "\n\n" + m.Body})
	u := "https://api.telegram.org/bot" + url.PathEscape(s.TelegramToken) + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return n.do(req)
}

func (n *Notifier) do(req *http.Request) error {
	res, err := n.Client.Do(req)
	if err != nil {
		// Do not echo URLs that may contain tokens.
		var ue *url.Error
		if errors.As(err, &ue) {
			return ue.Err
		}
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("HTTP %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// CanMail reports whether email to people (invites, password resets) can
// be sent: a mail server and a sender address are set.
func (s Settings) CanMail() bool {
	return s.SMTPHost != "" && (s.MailFrom != "" || strings.Contains(s.SMTPUser, "@"))
}

// From is the address email to people comes from, "" if it can't be sent.
func (s Settings) From() string {
	if !s.CanMail() {
		return ""
	}
	if s.MailFrom != "" {
		return s.MailFrom
	}
	return s.SMTPUser
}

// Attachment is a file in an email. Name is plain ASCII letters.
type Attachment struct {
	Name, Type string
	Data       io.Reader
	Size       int64
}

// ErrTooBig: the mail server doesn't take a message of that size.
var ErrTooBig = errors.New("too big for the mail server")

// MailTo sends one message to one address (not the alert recipients).
func (n *Notifier) MailTo(ctx context.Context, to, subject, body string) error {
	return n.MailFile(ctx, to, subject, body, nil)
}

// MailFile is MailTo with a file, if not nil.
func (n *Notifier) MailFile(ctx context.Context, to, subject, body string, file *Attachment) error {
	s := n.Load(ctx)
	if !s.CanMail() {
		return errors.New("email is not set up")
	}
	a, err := mail.ParseAddress(to)
	if err != nil || strings.ContainsAny(a.Address, "\r\n,") {
		return errors.New("invalid email address")
	}
	return sendMailTo(s, []string{a.Address}, Message{Title: subject, Body: body}, file)
}

func sendMail(s Settings, m Message) error {
	to := strings.Split(s.MailTo, ",")
	for i := range to {
		to[i] = strings.TrimSpace(to[i])
	}
	return sendMailTo(s, to, m, nil)
}

func sendMailTo(s Settings, to []string, m Message, file *Attachment) error {
	from := s.MailFrom
	if from == "" {
		from = s.SMTPUser
	}
	head := "From: Browsy <" + from + ">\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + headerSafe(m.Title) +
		"\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMIME-Version: 1.0\r\n"
	text := "Content-Type: text/plain; charset=utf-8\r\n\r\n" + strings.ReplaceAll(m.Body, "\n", "\r\n") + "\r\n"
	size, patience := int64(len(head)+len(text)), time.Minute
	if file != nil {
		size += file.Size/lineBytes*(lineBytes/3*4+2) + 1000
		patience = 15 * time.Minute
	}
	addr := net.JoinHostPort(s.SMTPHost, strconv.Itoa(s.SMTPPort))
	var auth smtp.Auth
	if s.SMTPUser != "" {
		auth = smtp.PlainAuth("", s.SMTPUser, s.SMTPPass, s.SMTPHost)
	}
	tlsConf := &tls.Config{ServerName: s.SMTPHost}
	dialer := &net.Dialer{Timeout: 20 * time.Second}
	var conn net.Conn
	var err error
	if s.SMTPPort == 465 {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConf)
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return err
	}
	conn.SetDeadline(time.Now().Add(patience))
	c, err := smtp.NewClient(conn, s.SMTPHost)
	if err != nil {
		conn.Close()
		return err
	}
	defer c.Close()
	if s.SMTPPort != 465 {
		// Encryption is required, not just used when offered: someone on
		// the network could otherwise remove the offer and read the mail.
		// Only a mail server on this machine may go without.
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsConf); err != nil {
				return err
			}
		} else if !localHost(s.SMTPHost) {
			return fmt.Errorf("%s does not offer encryption (STARTTLS); use port 465 or 587", s.SMTPHost)
		}
	}
	if auth != nil {
		if err := c.Auth(auth); err != nil {
			return err
		}
	}
	if ok, limit := c.Extension("SIZE"); ok {
		if n, err := strconv.ParseInt(limit, 10, 64); err == nil && n > 0 && size > n {
			return ErrTooBig
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, t := range to {
		if err := c.Rcpt(t); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if file == nil {
		_, err = io.WriteString(w, head+text)
	} else {
		err = writeWith(w, head, text, file)
	}
	if err != nil {
		return err // closing the connection drops the unfinished message
	}
	if err := w.Close(); err != nil {
		var said *textproto.Error
		if errors.As(err, &said) && (said.Code == 552 || said.Code == 523) {
			return ErrTooBig
		}
		return err
	}
	c.Quit() // it has the message, whatever it answers now
	return nil
}

// writeWith writes a message with a file.
func writeWith(w io.Writer, head, text string, file *Attachment) error {
	b := make([]byte, 16)
	rand.Read(b)
	edge := "browsy" + hex.EncodeToString(b)
	name := map[string]string{"filename": file.Name}
	if _, err := io.WriteString(w, head+"Content-Type: multipart/mixed; boundary="+edge+"\r\n\r\n--"+edge+"\r\n"+text+"\r\n--"+edge+
		"\r\nContent-Type: "+mime.FormatMediaType(file.Type, map[string]string{"name": file.Name})+
		"\r\nContent-Disposition: "+mime.FormatMediaType("attachment", name)+"\r\nContent-Transfer-Encoding: base64\r\n\r\n"); err != nil {
		return err
	}
	in, out := make([]byte, lineBytes*500), []byte{}
	var sent int64
	for {
		n, err := io.ReadFull(file.Data, in)
		sent += int64(n)
		out = out[:0]
		for rest := in[:n]; len(rest) > 0; {
			k := min(len(rest), lineBytes)
			out = append(base64.StdEncoding.AppendEncode(out, rest[:k]), "\r\n"...)
			rest = rest[k:]
		}
		if _, werr := w.Write(out); werr != nil {
			return werr
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if sent != file.Size {
		return errors.New("the file changed while it was sent")
	}
	_, err := io.WriteString(w, "--"+edge+"--\r\n")
	return err
}

// lineBytes make a line of 76 letters in base64.
const lineBytes = 57

func localHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// headerSafe makes a one-line header value; non-ASCII text (accents, °C) is
// MIME-encoded, which both ntfy and mail clients decode.
func headerSafe(s string) string {
	return mime.QEncoding.Encode("utf-8", strings.NewReplacer("\r", " ", "\n", " ").Replace(s))
}

func clamp(l int) int { return max(0, min(2, l)) }
