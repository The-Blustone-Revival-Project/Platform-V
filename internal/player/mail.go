// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

type Mailer interface {
	Send(context.Context, Mail) error
}
type SMTP struct {
	Host, Port, Mode, Username, Password, From, ReplyTo string
	NoAuth                                              bool
	Timeout                                             time.Duration
	// Optional roots for embedded deployments/tests; nil uses system trust.
	RootCAs *x509.CertPool
}

func validEmail(v string) bool {
	a, e := mail.ParseAddress(v)
	return e == nil && a.Address == v && !strings.ContainsAny(v, "\r\n")
}
func (s SMTP) Validate() error {
	if s.Host == "" || strings.ContainsAny(s.Host, "\r\n") || s.Port == "" || (s.Mode != "starttls" && s.Mode != "implicit") || !validEmail(s.From) || (s.ReplyTo != "" && !validEmail(s.ReplyTo)) || (!s.NoAuth && (s.Username == "" || s.Password == "")) {
		return errors.New("invalid SMTP configuration")
	}
	return nil
}

type loginAuth struct {
	username, password string
	step               int
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("SMTP TLS required")
	}
	return "LOGIN", nil, nil
}
func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	if a.step == 1 {
		return []byte(a.username), nil
	}
	if a.step == 2 {
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected SMTP challenge")
}
func (s SMTP) Send(ctx context.Context, m Mail) error {
	if e := s.Validate(); e != nil {
		return e
	}
	if !validEmail(m.To) {
		return errors.New("invalid recipient")
	}
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dial := net.Dialer{Timeout: timeout}
	conn, e := dial.DialContext(ctx, "tcp", net.JoinHostPort(s.Host, s.Port))
	if e != nil {
		return e
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	tlsConfig := &tls.Config{ServerName: s.Host, MinVersion: tls.VersionTLS12, RootCAs: s.RootCAs}
	if s.Mode == "implicit" {
		secure := tls.Client(conn, tlsConfig)
		if e = secure.HandshakeContext(ctx); e != nil {
			return e
		}
		conn = secure
	}
	client, e := smtp.NewClient(conn, s.Host)
	if e != nil {
		return e
	}
	defer client.Close()
	if s.Mode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("SMTP STARTTLS unavailable")
		}
		if e = client.StartTLS(tlsConfig); e != nil {
			return e
		}
	}
	if !s.NoAuth {
		_, auths := client.Extension("AUTH")
		var auth smtp.Auth
		if strings.Contains(" "+auths+" ", " PLAIN ") {
			auth = smtp.PlainAuth("", s.Username, s.Password, s.Host)
		} else if strings.Contains(" "+auths+" ", " LOGIN ") {
			auth = &loginAuth{username: s.Username, password: s.Password}
		} else {
			return errors.New("SMTP authentication unavailable")
		}
		if e = client.Auth(auth); e != nil {
			return e
		}
	}
	if e = client.Mail(s.From); e != nil {
		return e
	}
	if e = client.Rcpt(m.To); e != nil {
		return e
	}
	writer, e := client.Data()
	if e != nil {
		return e
	}
	contact := s.ReplyTo
	if contact == "" {
		contact = s.From
	}
	content, boundary, e := mimeNotification(m, contact)
	if e != nil {
		return e
	}
	n, e := notification(m, contact)
	if e != nil {
		return e
	}
	message := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s [PVID %d]\r\nMessage-ID: <%s@platformv.invalid>\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=\"%s\"\r\n", s.From, m.To, n.Title, m.PVID, m.ID, time.Now().UTC().Format(time.RFC1123Z), boundary)
	if s.ReplyTo != "" {
		message += "Reply-To: " + s.ReplyTo + "\r\n"
	}
	message += "\r\n" + string(content)
	if _, e = writer.Write([]byte(message)); e != nil {
		return e
	}
	if e = writer.Close(); e != nil {
		return e
	}
	_ = client.Quit()
	return nil
}

// Drain sends outside SQLite transactions. Acceptance and progress are recorded
// afterward. A crash in between can duplicate a notification, with the same ID;
// SMTP provides no exactly-once delivery or proof of external completion.
func (s *Service) Drain(ctx context.Context, mailer Mailer, maxAttempts int) error {
	if mailer == nil {
		return nil
	}
	if maxAttempts < 1 {
		maxAttempts = 8
	}
	jobs := []Mail{}
	if e := s.change(ctx, func(st *State, _ *sql.Tx) error {
		for _, m := range st.Mail {
			if !m.Done && !s.now().Before(m.Next) && m.Attempts < maxAttempts {
				jobs = append(jobs, m)
				if len(jobs) >= 20 {
					break
				}
			}
		}
		return nil
	}); e != nil {
		return e
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delivery := mailer.Send(ctx, job)
		e := s.change(ctx, func(st *State, _ *sql.Tx) error {
			m, ok := st.Mail[job.ID]
			if !ok || m.Done {
				return nil
			}
			m.Attempts++
			m.Next = s.now().Add(time.Minute * time.Duration(1<<min(m.Attempts, 10)))
			status := "pending"
			if delivery == nil {
				m.Done = true
				status = "submitted"
			} else if m.Attempts >= maxAttempts {
				m.Done = true
				status = "failed"
			}
			st.Mail[m.ID] = m
			r, ok := st.Requests[m.RequestID]
			if ok {
				for i := range r.External {
					if r.External[i].ServerID == m.ServerID {
						r.External[i].Status = status
					}
				}
				st.Requests[r.ID] = r
			}
			return nil
		})
		if e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) Run(ctx context.Context, mailer Mailer, attempts int, log *slog.Logger) {
	notifications := time.NewTicker(15 * time.Second)
	defer notifications.Stop()
	mailTick := time.NewTicker(time.Minute)
	defer mailTick.Stop()
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-notifications.C:
			if e := s.NotificationsTick(ctx); e != nil {
				log.Error("notification_scheduler_failed")
			}
		case <-mailTick.C:
			if e := s.CompleteDeletions(ctx); e != nil {
				log.Error("player_deletion_pending")
			}
			if e := s.Drain(ctx, mailer, attempts); e != nil {
				log.Error("mail_outbox_failed")
			}
		case <-cleanup.C:
			if e := s.Cleanup(ctx); e != nil {
				log.Error("player_cleanup_failed")
			}
			if e := s.CleanPhotos(ctx); e != nil {
				log.Error("photo_cleanup_failed")
			}
		}
	}
}
