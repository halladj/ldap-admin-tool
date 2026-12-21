package mail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"os/exec"
	"strings"

	"github.com/halladj/ldap-admin-tool/internal/validate"
)

// WelcomeEmail contains the information needed to send a welcome email with credentials.
type WelcomeEmail struct {
	From      string
	To        string
	FirstName string
	LastName  string
	UID       string
	PDF       []byte
	// Support is the help contact address; the line is omitted when empty.
	Support string
	// PasswordReset sends the "your password was changed" variant instead of
	// the welcome message (same credentials PDF attached).
	PasswordReset bool
}

// SendWelcome sends a welcome email with LDAP credentials and PDF attachment.
func SendWelcome(e WelcomeEmail) error {
	// Header values go straight into the message passed to `sendmail -t`:
	// reject anything that could inject extra headers or recipients.
	if err := validate.Email(e.To); err != nil {
		return fmt.Errorf("refusing to send welcome email: %w", err)
	}
	if err := validate.Email(e.From); err != nil {
		return fmt.Errorf("invalid sender address: %w", err)
	}
	domain := e.From[strings.LastIndex(e.From, "@")+1:]
	help := ""
	if e.Support != "" {
		if err := validate.Email(e.Support); err != nil {
			return fmt.Errorf("invalid support address: %w", err)
		}
		help = "\nFor any help or questions, contact " + e.Support + ".\n"
	}
	subject := fmt.Sprintf("Your %s LDAP Account Credentials", domain)
	intro := fmt.Sprintf("Your LDAP account on %s has been created.", domain)
	if e.PasswordReset {
		subject = fmt.Sprintf("Your %s LDAP password has been changed", domain)
		intro = fmt.Sprintf("The password of your LDAP account on %s has been changed by an administrator.", domain)
	}
	body := fmt.Sprintf(`Hello %s %s,

%s

Your credentials are attached as a PDF document. Please keep them safe.

Username: %s

Please change your password after your first login.
%s
--
%s Admin Team

This is an automatically generated email, please do not reply.
`, e.FirstName, e.LastName, intro, e.UID, help, domain)

	var msg bytes.Buffer
	mw := multipart.NewWriter(&msg)

	// Email headers
	fmt.Fprintf(&msg, "From: %s\r\n", e.From)
	fmt.Fprintf(&msg, "To: %s\r\n", e.To)
	fmt.Fprintf(&msg, "Subject: %s\r\n", subject)
	fmt.Fprintf(&msg, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&msg, "Content-Type: multipart/mixed; boundary=%s\r\n\r\n", mw.Boundary())

	// Text part
	textHeader := make(textproto.MIMEHeader)
	textHeader.Set("Content-Type", "text/plain; charset=utf-8")
	part, err := mw.CreatePart(textHeader)
	if err != nil {
		return fmt.Errorf("failed to create text part: %w", err)
	}
	fmt.Fprintf(part, "%s\r\n", body)

	// PDF attachment
	pdfHeader := make(textproto.MIMEHeader)
	pdfHeader.Set("Content-Type", `application/pdf; name="ldap_credentials.pdf"`)
	pdfHeader.Set("Content-Transfer-Encoding", "base64")
	pdfHeader.Set("Content-Disposition", `attachment; filename="ldap_credentials.pdf"`)
	pdfPart, err := mw.CreatePart(pdfHeader)
	if err != nil {
		return fmt.Errorf("failed to create PDF part: %w", err)
	}
	enc := base64.NewEncoder(base64.StdEncoding, pdfPart)
	if _, err := enc.Write(e.PDF); err != nil {
		return fmt.Errorf("failed to encode PDF: %w", err)
	}
	enc.Close()

	mw.Close()

	cmd := exec.Command("/usr/sbin/sendmail", "-t", "-oi")
	cmd.Stdin = &msg

	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sendmail failed: %w: %s", err, string(output))
	}

	return nil
}
