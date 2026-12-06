// Package mail implements Relay's inbound IMAP/POP3 pipeline, outbound SMTP
// notifications and the identity/quarantine rules around email participation.
package mail

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"
	gomail "github.com/emersion/go-message/mail"
)

// ErrTooLarge is returned when a raw or decoded message exceeds the configured
// mail.max_message_bytes budget.
var ErrTooLarge = errors.New("mail message exceeds the configured size limit")

// AttachmentData is a bounded inbound attachment held in memory until the post
// or comment is accepted.
type AttachmentData struct {
	Filename    string
	ContentType string
	Data        []byte
}

// Parsed is a normalized inbound email.
type Parsed struct {
	MessageID   string
	InReplyTo   []string
	References  []string
	FromEmail   string
	FromName    string
	Recipients  []string
	Subject     string
	Text        string
	HTML        string
	Attachments []AttachmentData
	AutoReply   bool
	Precedence  string
	AuthResults string
	Date        time.Time
}

var (
	subjectTokenRe = regexp.MustCompile(`(?i)\[(?:id|relay):([a-z0-9][a-z0-9-]*)\]`)
	subjectTagRe   = regexp.MustCompile(`(?:^|\s)#([A-Za-z0-9][A-Za-z0-9_-]{0,23})`)
	htmlScriptRe   = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)\s*>`)
	htmlBreakRe    = regexp.MustCompile(`(?i)<(?:br|/p|/div|/li|/tr|/h[1-6])\s*/?>`)
	htmlTagRe      = regexp.MustCompile(`(?s)<[^>]+>`)
	multiBlankRe   = regexp.MustCompile(`\n{3,}`)
	multiSpaceRe   = regexp.MustCompile(`[ \t]{2,}`)
	replyAttribRe  = regexp.MustCompile(`(?i)^(on .+ (wrote|a écrit|schrieb)|-{2,}\s*(original message|forwarded message|ursprüngliche nachricht)|from:\s+.+)$`)
	signatureRe    = regexp.MustCompile(`(?i)^(sent from my |--\s*$|_{10,}$|get outlook for )`)
)

// ParseMessage decodes MIME, picks a text body, sanitizes HTML-only mail and
// collects attachments. It never logs or stores raw content by itself.
func ParseMessage(raw []byte, maxBytes int64) (*Parsed, error) {
	if maxBytes > 0 && int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%w: %d > %d", ErrTooLarge, len(raw), maxBytes)
	}
	reader, err := gomail.CreateReader(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return nil, fmt.Errorf("parse message: %w", err)
	}
	p := &Parsed{}
	h := reader.Header
	if id, idErr := h.MessageID(); idErr == nil {
		p.MessageID = NormalizeMessageID(id)
	}
	p.InReplyTo = normalizeIDs(msgIDList(&h, "In-Reply-To"))
	p.References = normalizeIDs(msgIDList(&h, "References"))
	if from, addrErr := h.AddressList("From"); addrErr == nil && len(from) > 0 {
		p.FromEmail = strings.ToLower(strings.TrimSpace(from[0].Address))
		p.FromName = strings.TrimSpace(from[0].Name)
	}
	if p.FromEmail == "" {
		if hdr := h.Get("From"); hdr != "" {
			if addr, addrErr := mail.ParseAddress(hdr); addrErr == nil {
				p.FromEmail = strings.ToLower(strings.TrimSpace(addr.Address))
				p.FromName = strings.TrimSpace(addr.Name)
			}
		}
	}
	p.Recipients = collectRecipients(&h)
	if subject, subjErr := h.Subject(); subjErr == nil {
		p.Subject = strings.TrimSpace(subject)
	}
	if date, dateErr := h.Date(); dateErr == nil {
		p.Date = date
	}
	if v := strings.TrimSpace(h.Get("Auto-Submitted")); v != "" && !strings.EqualFold(v, "no") {
		p.AutoReply = true
	}
	if v := strings.TrimSpace(h.Get("X-Autoreply")); v != "" {
		p.AutoReply = true
	}
	if v := strings.TrimSpace(h.Get("X-Autorespond")); v != "" {
		p.AutoReply = true
	}
	p.Precedence = strings.ToLower(strings.TrimSpace(h.Get("Precedence")))
	p.AuthResults = strings.TrimSpace(h.Get("Authentication-Results"))

	total := int64(0)
	for {
		part, partErr := reader.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil && !message.IsUnknownCharset(partErr) {
			_ = reader.Close()
			return nil, fmt.Errorf("read part: %w", partErr)
		}
		if part == nil {
			if partErr != nil {
				continue
			}
			break
		}
		remaining := maxBytes - total
		if maxBytes > 0 && remaining <= 0 {
			_ = reader.Close()
			return nil, fmt.Errorf("%w: decoded content too large", ErrTooLarge)
		}
		body, readErr := readLimited(part.Body, remaining, maxBytes)
		total += int64(len(body))
		if readErr != nil {
			_ = reader.Close()
			return nil, readErr
		}
		contentType := strings.ToLower(part.Header.Get("Content-Type"))
		disposition := strings.ToLower(part.Header.Get("Content-Disposition"))
		filename := partFilename(part)
		if filename != "" || strings.Contains(disposition, "attachment") {
			if filename == "" {
				filename = "attachment"
			}
			p.Attachments = append(p.Attachments, AttachmentData{
				Filename:    filename,
				ContentType: strings.TrimSpace(strings.Split(contentType, ";")[0]),
				Data:        body,
			})
			continue
		}
		switch {
		case strings.HasPrefix(contentType, "text/plain") && p.Text == "":
			p.Text = string(body)
		case strings.HasPrefix(contentType, "text/html") && p.HTML == "":
			p.HTML = string(body)
		}
	}
	_ = reader.Close()

	if strings.TrimSpace(p.Text) == "" && strings.TrimSpace(p.HTML) != "" {
		p.Text = HTMLToText(p.HTML)
	}
	p.Text = normalizeNewlines(p.Text)
	p.HTML = normalizeNewlines(p.HTML)
	return p, nil
}

func readLimited(r io.Reader, remaining, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return io.ReadAll(io.LimitReader(r, 32<<20))
	}
	if remaining <= 0 {
		return nil, ErrTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(r, remaining+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > remaining {
		return nil, fmt.Errorf("%w: decoded content too large", ErrTooLarge)
	}
	return body, nil
}

func partFilename(part *gomail.Part) string {
	if ah, ok := part.Header.(*gomail.AttachmentHeader); ok {
		if name, err := ah.Filename(); err == nil {
			return strings.TrimSpace(name)
		}
	}
	if name := strings.TrimSpace(part.Header.Get("Content-Disposition")); name != "" {
		if _, params, err := mimeParseDisposition(name); err == nil {
			return strings.TrimSpace(params["filename"])
		}
	}
	return ""
}

func mimeParseDisposition(raw string) (string, map[string]string, error) {
	// net/mail's ParseMediaType is a better fit but this helper keeps the call
	// site readable and tolerant of malformed vendor headers.
	parts := strings.SplitN(raw, ";", 2)
	params := map[string]string{}
	for _, kv := range strings.Split(strings.TrimSpace(strings.Join(parts[1:], ";")), ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if !ok {
			continue
		}
		params[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return strings.ToLower(strings.TrimSpace(parts[0])), params, nil
}

func collectRecipients(h *gomail.Header) []string {
	var out []string
	seen := map[string]bool{}
	add := func(raw string) {
		addrs, err := mail.ParseAddressList(raw)
		if err != nil {
			if addr, singleErr := mail.ParseAddress(strings.TrimSpace(raw)); singleErr == nil {
				addrs = []*mail.Address{addr}
			} else {
				return
			}
		}
		for _, addr := range addrs {
			a := strings.ToLower(strings.TrimSpace(addr.Address))
			if a != "" && !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	for _, key := range []string{"To", "Cc", "Delivered-To", "X-Original-To", "Envelope-To", "Apparently-To"} {
		for _, v := range h.Values(key) {
			add(v)
		}
	}
	return out
}

func msgIDList(h *gomail.Header, key string) []string {
	ids, err := h.MsgIDList(key)
	if err != nil {
		return nil
	}
	return ids
}

func normalizeIDs(ids []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = NormalizeMessageID(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// NormalizeMessageID strips angle brackets and lowercases an RFC 5322 id.
func NormalizeMessageID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "<")
	id = strings.TrimSuffix(id, ">")
	return strings.ToLower(strings.TrimSpace(id))
}

// HTMLToText is a deliberately conservative HTML-to-text converter: it removes
// scripts/styles, turns block boundaries into newlines and strips tags.
func HTMLToText(in string) string {
	s := htmlScriptRe.ReplaceAllString(in, " ")
	s = htmlBreakRe.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(multiSpaceRe.ReplaceAllString(lines[i], " "))
	}
	return multiBlankRe.ReplaceAllString(strings.TrimSpace(strings.Join(lines, "\n")), "\n\n")
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.TrimSpace(s)
}

// StripQuoted removes the quoted history and signature from a reply body.
func StripQuoted(body string) string {
	body = normalizeNewlines(body)
	lines := strings.Split(body, "\n")
	kept := make([]string, 0, len(lines))
	seenContent := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if signatureRe.MatchString(trimmed) {
			break
		}
		if strings.HasPrefix(trimmed, ">") {
			break
		}
		if seenContent && replyAttribRe.MatchString(trimmed) {
			// A bare "From: ..." only starts quoted history when the next lines
			// look like Sent/Date/To/Subject, not when the user wrote it.
			if !strings.HasPrefix(strings.ToLower(trimmed), "from:") || looksQuotedHeader(lines[i+1:]) {
				break
			}
		}
		if strings.Contains(strings.ToLower(trimmed), "wrote:") && strings.HasPrefix(strings.ToLower(trimmed), "on ") {
			break
		}
		if trimmed != "" {
			seenContent = true
		}
		kept = append(kept, line)
	}
	out := strings.TrimSpace(strings.Join(kept, "\n"))
	if out == "" {
		return strings.TrimSpace(body)
	}
	return out
}

func looksQuotedHeader(next []string) bool {
	for _, line := range next {
		lower := strings.ToLower(strings.TrimSpace(line))
		if lower == "" {
			continue
		}
		for _, prefix := range []string{"sent:", "date:", "to:", "subject:", "sent from"} {
			if strings.HasPrefix(lower, prefix) {
				return true
			}
		}
		return false
	}
	return false
}

// SubjectToken extracts a [id:post] or [relay:post] token.
func SubjectToken(subject string) (string, string) {
	m := subjectTokenRe.FindStringSubmatch(subject)
	if m == nil {
		return "", subject
	}
	clean := strings.TrimSpace(subjectTokenRe.ReplaceAllString(subject, " "))
	clean = strings.Join(strings.Fields(clean), " ")
	return strings.ToLower(m[1]), clean
}

// SubjectTags and CleanSubject extract #tags and return the heading text.
func SubjectTags(subject string) (string, []string) {
	matches := subjectTagRe.FindAllStringSubmatch(subject, -1)
	tags := make([]string, 0, len(matches))
	seen := map[string]bool{}
	for _, m := range matches {
		tag := strings.ToLower(strings.TrimPrefix(m[1], "#"))
		if tag != "" && !seen[tag] {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}
	clean := subjectTagRe.ReplaceAllString(subject, " ")
	clean = strings.Join(strings.Fields(strings.TrimSpace(clean)), " ")
	return clean, tags
}

// SplitPlusAddress parses base+slug@domain, returning the base address and the
// optional slug.
func SplitPlusAddress(address string) (base, slug string) {
	address = strings.ToLower(strings.TrimSpace(address))
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return address, ""
	}
	local := address[:at]
	domain := address[at:]
	baseLocal, suffix, hasPlus := strings.Cut(local, "+")
	if !hasPlus {
		return address, ""
	}
	return baseLocal + domain, suffix
}

// ResolveRecipient finds the configured inbox among To/Cc/Delivered-To headers
// and returns the plus-address Space slug. addressed reports whether any header
// matched the configured address.
func ResolveRecipient(configured string, recipients []string) (slug string, addressed bool) {
	base, _ := SplitPlusAddress(configured)
	base = strings.ToLower(strings.TrimSpace(base))
	if base == "" {
		return "", false
	}
	matchedBase := false
	for _, rcpt := range recipients {
		rbase, suffix := SplitPlusAddress(rcpt)
		if !strings.EqualFold(rbase, base) {
			continue
		}
		matchedBase = true
		if suffix != "" {
			return strings.ToLower(strings.TrimSpace(suffix)), true
		}
	}
	return "", matchedBase
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max])) + "\n\n…"
}

func truncatePlain(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max])) + "…"
}
