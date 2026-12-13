// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

// Exercise the real net/smtp path against a private TLS relay. No messages or
// credentials are submitted to an external provider by this test.
func TestSMTPSTARTTLSLoginAndSubmission(t *testing.T) {
	certServer := httptest.NewTLSServer(nil)
	cert := certServer.TLS.Certificates[0]
	parsed := certServer.Certificate()
	certServer.Close()
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			done <- e
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		reader := textproto.NewReader(bufio.NewReader(conn))
		writer := textproto.NewWriter(bufio.NewWriter(conn))
		fail := func(e error) { done <- e }
		write := func(line string) error { return writer.PrintfLine("%s", line) }
		if e = write("220 local-test ESMTP"); e != nil {
			fail(e)
			return
		}
		line, e := reader.ReadLine()
		if e != nil || !strings.HasPrefix(line, "EHLO ") {
			fail(fmt.Errorf("missing EHLO"))
			return
		}
		_ = write("250-local-test\r\n250-STARTTLS\r\n250 AUTH LOGIN")
		line, e = reader.ReadLine()
		if e != nil || line != "STARTTLS" {
			fail(fmt.Errorf("missing STARTTLS"))
			return
		}
		_ = write("220 Begin TLS")
		secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		if e = secure.Handshake(); e != nil {
			fail(e)
			return
		}
		reader = textproto.NewReader(bufio.NewReader(secure))
		writer = textproto.NewWriter(bufio.NewWriter(secure))
		line, e = reader.ReadLine()
		if e != nil || !strings.HasPrefix(line, "EHLO ") {
			fail(fmt.Errorf("missing secure EHLO"))
			return
		}
		_ = write("250-local-test\r\n250 AUTH LOGIN")
		line, e = reader.ReadLine()
		if e != nil || line != "AUTH LOGIN" {
			fail(fmt.Errorf("missing AUTH LOGIN"))
			return
		}
		_ = write("334 VXNlcm5hbWU6")
		line, e = reader.ReadLine()
		if e != nil || line != base64.StdEncoding.EncodeToString([]byte("fixture-user")) {
			fail(fmt.Errorf("wrong username"))
			return
		}
		_ = write("334 UGFzc3dvcmQ6")
		line, e = reader.ReadLine()
		if e != nil || line != base64.StdEncoding.EncodeToString([]byte("fixture-password")) {
			fail(fmt.Errorf("wrong credential"))
			return
		}
		_ = write("235 Authenticated")
		for _, prefix := range []string{"MAIL FROM:", "RCPT TO:"} {
			line, e = reader.ReadLine()
			if e != nil || !strings.HasPrefix(line, prefix) {
				fail(fmt.Errorf("missing envelope command"))
				return
			}
			_ = write("250 OK")
		}
		line, e = reader.ReadLine()
		if e != nil || line != "DATA" {
			fail(fmt.Errorf("missing DATA"))
			return
		}
		_ = write("354 Send message")
		body, e := reader.ReadDotBytes()
		if e != nil || !strings.Contains(string(body), "Message-ID: <fixture-message@platformv.invalid>") || strings.Contains(string(body), "fixture-password") {
			fail(fmt.Errorf("invalid message content"))
			return
		}
		_ = write("250 Queued")
		line, e = reader.ReadLine()
		if e != nil || line != "QUIT" {
			fail(fmt.Errorf("missing QUIT"))
			return
		}
		_ = write("221 Goodbye")
		done <- nil
	}()
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	smtp := SMTP{Host: host, Port: port, Mode: "starttls", Username: "fixture-user", Password: "fixture-password", From: "from@example.invalid", ReplyTo: "support@example.invalid", RootCAs: roots, Timeout: 5 * time.Second}
	if e = smtp.Send(context.Background(), Mail{ID: "fixture-message", To: "owner@example.invalid", Kind: "deletion", RequestID: "fixture-request", ServerID: 4, PVID: 123}); e != nil {
		t.Fatal(e)
	}
	if e = <-done; e != nil {
		t.Fatal(e)
	}
}
