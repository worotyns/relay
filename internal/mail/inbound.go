package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/worotyns/relay/internal/config"
	"github.com/worotyns/relay/internal/store"
)

// FetchedMessage is one raw inbound message and its transport identifier.
type FetchedMessage struct {
	UID      string
	Raw      []byte
	TooLarge bool
	Size     int64
}

// Cursor is the next transport position to persist after a poll.
type Cursor struct {
	UIDValidity uint32
	UID         uint32
	UIDL        string
}

// Fetcher abstracts IMAP and POP3 so tests can use a fake inbox.
type Fetcher interface {
	Fetch(ctx context.Context, account *store.MailAccount) ([]FetchedMessage, *Cursor, error)
	Test(ctx context.Context) error
}

func newFetcher(cfg *config.Config) Fetcher {
	if cfg.Mail.Inbound.Driver == "pop3" {
		return &pop3Fetcher{cfg: cfg.Mail.Inbound, maxBytes: cfg.Mail.MaxMessageBytes}
	}
	return &imapFetcher{cfg: cfg.Mail.Inbound, maxBytes: cfg.Mail.MaxMessageBytes}
}

// IMAP -----------------------------------------------------------------------

type imapFetcher struct {
	cfg      config.MailInboundConfig
	maxBytes int64
}

func (f *imapFetcher) dial() (*imapclient.Client, error) {
	addr := net.JoinHostPort(f.cfg.Host, strconv.Itoa(f.cfg.Port))
	opts := &imapclient.Options{
		Dialer: &net.Dialer{Timeout: 20 * time.Second},
	}
	if f.cfg.TLS {
		opts.TLSConfig = &tls.Config{ServerName: f.cfg.Host, MinVersion: tls.VersionTLS12}
		return imapclient.DialTLS(addr, opts)
	}
	return imapclient.DialInsecure(addr, opts)
}

func (f *imapFetcher) connect(ctx context.Context) (*imapclient.Client, *imap.SelectData, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	client, err := f.dial()
	if err != nil {
		return nil, nil, fmt.Errorf("connect imap: %w", err)
	}
	if err := client.WaitGreeting(); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("imap greeting: %w", err)
	}
	if err := client.Login(f.cfg.Username, f.cfg.Password).Wait(); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("imap login: %w", err)
	}
	selectData, err := client.Select(f.cfg.Mailbox, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		_ = client.Logout().Wait()
		return nil, nil, fmt.Errorf("imap select %s: %w", f.cfg.Mailbox, err)
	}
	return client, selectData, nil
}

func (f *imapFetcher) Fetch(ctx context.Context, account *store.MailAccount) ([]FetchedMessage, *Cursor, error) {
	client, data, err := f.connect(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = client.Logout().Wait() }()
	cursor := &Cursor{UIDValidity: data.UIDValidity}
	start := account.LastUID + 1
	if data.UIDValidity != account.LastUIDValidity || account.LastUID == 0 {
		start = 1
		cursor.UID = 0
	} else {
		cursor.UID = account.LastUID
	}
	if data.NumMessages == 0 {
		return nil, cursor, nil
	}
	set := imap.UIDSet{}
	set.AddRange(imap.UID(start), 0) // 0 means * in go-imap's numset
	section := &imap.FetchItemBodySection{Peek: true}
	cmd := client.Fetch(set, &imap.FetchOptions{
		UID:        true,
		RFC822Size: true,
		BodySection: []*imap.FetchItemBodySection{
			section,
		},
	})
	var out []FetchedMessage
	for {
		msg := cmd.Next()
		if msg == nil {
			break
		}
		buf, err := msg.Collect()
		if err != nil {
			_ = cmd.Close()
			return nil, nil, fmt.Errorf("imap fetch: %w", err)
		}
		uid := uint32(buf.UID)
		if uid > cursor.UID {
			cursor.UID = uid
		}
		raw := buf.FindBodySection(section)
		fm := FetchedMessage{UID: strconv.FormatUint(uint64(buf.UID), 10), Raw: raw, Size: buf.RFC822Size}
		if f.maxBytes > 0 && buf.RFC822Size > f.maxBytes {
			fm.TooLarge = true
			fm.Raw = nil
		}
		out = append(out, fm)
	}
	if err := cmd.Close(); err != nil {
		return nil, nil, fmt.Errorf("imap fetch close: %w", err)
	}
	return out, cursor, nil
}

func (f *imapFetcher) Test(ctx context.Context) error {
	client, _, err := f.connect(ctx)
	if err != nil {
		return err
	}
	return client.Logout().Wait()
}

// POP3 -----------------------------------------------------------------------

type pop3Fetcher struct {
	cfg      config.MailInboundConfig
	maxBytes int64
}

type pop3Conn struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
}

func dialPOP3(cfg config.MailInboundConfig) (*pop3Conn, error) {
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := &net.Dialer{Timeout: 20 * time.Second}
	var conn net.Conn
	var err error
	if cfg.TLS {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{
			ServerName: cfg.Host, MinVersion: tls.VersionTLS12,
		})
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Minute))
	return &pop3Conn{conn: conn, r: bufio.NewReader(conn), w: bufio.NewWriter(conn)}, nil
}

func (c *pop3Conn) cmd(format string, args ...any) (string, error) {
	if _, err := fmt.Fprintf(c.w, format+"\r\n", args...); err != nil {
		return "", err
	}
	if err := c.w.Flush(); err != nil {
		return "", err
	}
	line, err := c.readLine()
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(line, "+OK") {
		return "", errors.New(line)
	}
	return line, nil
}

func (c *pop3Conn) readLine() (string, error) {
	line, err := c.r.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (c *pop3Conn) login(username, password string) error {
	if _, err := c.readLine(); err != nil {
		return fmt.Errorf("pop3 greeting: %w", err)
	}
	if _, err := c.cmd("USER %s", username); err != nil {
		return fmt.Errorf("pop3 user: %w", err)
	}
	if _, err := c.cmd("PASS %s", password); err != nil {
		return fmt.Errorf("pop3 auth: %w", err)
	}
	return nil
}

func (c *pop3Conn) quit() {
	_, _ = c.cmd("QUIT")
	_ = c.conn.Close()
}

func (f *pop3Fetcher) connect() (*pop3Conn, error) {
	conn, err := dialPOP3(f.cfg)
	if err != nil {
		return nil, fmt.Errorf("connect pop3: %w", err)
	}
	if err := conn.login(f.cfg.Username, f.cfg.Password); err != nil {
		conn.conn.Close()
		return nil, err
	}
	return conn, nil
}

func (f *pop3Fetcher) Fetch(ctx context.Context, account *store.MailAccount) ([]FetchedMessage, *Cursor, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	conn, err := f.connect()
	if err != nil {
		return nil, nil, err
	}
	defer conn.quit()
	if _, err := conn.cmd("UIDL"); err != nil {
		return nil, nil, fmt.Errorf("pop3 uidl: %w", err)
	}
	type entry struct {
		num int
		uid string
	}
	var entries []entry
	for {
		line, err := conn.readLine()
		if err != nil {
			return nil, nil, fmt.Errorf("pop3 uidl read: %w", err)
		}
		if line == "." {
			break
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		num, _ := strconv.Atoi(fields[0])
		entries = append(entries, entry{num: num, uid: fields[1]})
	}
	start := 0
	if account.LastUIDL != "" {
		for i, e := range entries {
			if e.uid == account.LastUIDL {
				start = i + 1
				break
			}
		}
	}
	cursor := &Cursor{UIDL: account.LastUIDL}
	var out []FetchedMessage
	for _, e := range entries[start:] {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if _, err := conn.cmd("RETR %d", e.num); err != nil {
			return nil, nil, fmt.Errorf("pop3 retr %d: %w", e.num, err)
		}
		var raw strings.Builder
		for {
			line, err := conn.readLine()
			if err != nil {
				return nil, nil, fmt.Errorf("pop3 body read: %w", err)
			}
			if line == "." {
				break
			}
			if strings.HasPrefix(line, "..") {
				line = line[1:]
			}
			if f.maxBytes > 0 && int64(raw.Len()+len(line)+2) > f.maxBytes {
				// Drain the rest so the connection stays in sync.
				for {
					more, rerr := conn.readLine()
					if rerr != nil || more == "." {
						break
					}
				}
				out = append(out, FetchedMessage{UID: e.uid, TooLarge: true, Size: int64(raw.Len())})
				raw.Reset()
				break
			}
			raw.WriteString(line)
			raw.WriteString("\r\n")
		}
		if raw.Len() > 0 {
			out = append(out, FetchedMessage{UID: e.uid, Raw: []byte(raw.String()), Size: int64(raw.Len())})
		}
		cursor.UIDL = e.uid
	}
	return out, cursor, nil
}

func (f *pop3Fetcher) Test(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	conn, err := f.connect()
	if err != nil {
		return err
	}
	conn.quit()
	return nil
}
