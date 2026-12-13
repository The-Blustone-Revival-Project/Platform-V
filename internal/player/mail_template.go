// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	texttemplate "text/template"
)

//go:embed templates/partner.html templates/partner.txt
var mailTemplates embed.FS
var htmlMail = template.Must(template.ParseFS(mailTemplates, "templates/partner.html"))
var plainMail = texttemplate.Must(texttemplate.ParseFS(mailTemplates, "templates/partner.txt"))

type Notification struct {
	Title, Label, Purpose, Instruction, Contact, RequestID string
	PVID                                                   uint32
	ServerID                                               int32
}

func notification(m Mail, contact string) (Notification, error) {
	n := Notification{Contact: contact, RequestID: m.RequestID, PVID: m.PVID, ServerID: m.ServerID}
	switch m.Kind {
	case "export":
		n.Title = "Player data export request"
		n.Label = "Export"
		n.Purpose = "a copy of their account data"
		n.Instruction = "Prepare an export of the player data held by your service for this PVID, including associated player-owned records where applicable. Coordinate secure delivery with the platform contact; do not attach the archive to an ordinary email."
	case "deletion":
		n.Title = "Player data deletion request"
		n.Label = "Deletion"
		n.Purpose = "deletion of their identifiable account data"
		n.Instruction = "Erase identifiable data associated with this PVID, including identifiable fields in player-owned server records where applicable. Preserve numeric IDs and required reference rows so relationships remain intact. Disable anonymized server records rather than reusing their IDs."
	default:
		return n, errors.New("invalid notification kind")
	}
	return n, nil
}

// RenderNotification produces both alternatives from the same data. It never
// receives Discord identity, OTP, vs_token or archive bytes.
func RenderNotification(m Mail, contact string) (plain, html []byte, err error) {
	n, e := notification(m, contact)
	if e != nil {
		return nil, nil, e
	}
	var a, b bytes.Buffer
	if e = plainMail.ExecuteTemplate(&a, "partner.txt", n); e != nil {
		return nil, nil, e
	}
	if e = htmlMail.ExecuteTemplate(&b, "partner.html", n); e != nil {
		return nil, nil, e
	}
	return a.Bytes(), b.Bytes(), nil
}
func mimeNotification(m Mail, contact string) ([]byte, string, error) {
	plain, html, e := RenderNotification(m, contact)
	if e != nil {
		return nil, "", e
	}
	var body bytes.Buffer
	multi := multipart.NewWriter(&body)
	for _, part := range []struct {
		kind string
		data []byte
	}{{"text/plain", plain}, {"text/html", html}} {
		header := textproto.MIMEHeader{"Content-Type": {part.kind + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"}}
		writer, e := multi.CreatePart(header)
		if e != nil {
			return nil, "", e
		}
		encoded := quotedprintable.NewWriter(writer)
		if _, e = encoded.Write(part.data); e != nil {
			return nil, "", e
		}
		if e = encoded.Close(); e != nil {
			return nil, "", e
		}
	}
	if e = multi.Close(); e != nil {
		return nil, "", e
	}
	return body.Bytes(), multi.Boundary(), nil
}
