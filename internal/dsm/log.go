package dsm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// LogEntry is one line of the system or connection log
// (SYNO.Core.SyslogClient.Log list).
type LogEntry struct {
	// Time is in the NAS's time zone, like "2026/12/01 18:56:08".
	Time string `json:"time"`
	// Level is like "info", "warn" or "err".
	Level string `json:"level"`
	// Type is like "System" or "Connection".
	Type string `json:"logtype"`
	// Who is the user the line is about, or "SYSTEM". For a failed sign-in
	// it is the name that was typed, which need not be a user.
	Who string `json:"who"`
	// Message is the text, with values in brackets, like
	// "User [alice] from [192.168.1.5] signed in to [DSM] successfully via [password].".
	// It holds what was typed at a sign-in, so it is untrusted input.
	Message string `json:"descr"`
}

// LogQuery selects log lines.
type LogQuery struct {
	// Type is "system" or "connection".
	Type string
	// From and To bound the time when not zero.
	From, To time.Time
	// Keyword keeps lines that contain it, as DSM matches it.
	Keyword string
}

// LogPage is how many lines Logs asks for at a time. A page of 1,000 takes
// a fraction of a second, well within the HTTP timeout.
const LogPage = 1000

func (q LogQuery) params(offset, limit int) url.Values {
	p := url.Values{
		"logtype": {q.Type},
		"offset":  {strconv.Itoa(offset)},
		"limit":   {strconv.Itoa(limit)},
	}
	if !q.From.IsZero() {
		p.Set("date_from", strconv.FormatInt(q.From.Unix(), 10))
	}
	if !q.To.IsZero() {
		p.Set("date_to", strconv.FormatInt(q.To.Unix(), 10))
	}
	if q.Keyword != "" {
		p.Set("keyword", q.Keyword)
	}
	return p
}

type logAnswer struct {
	Total *int        `json:"total"`
	Items *[]LogEntry `json:"items"`
}

func (c *Client) logPage(ctx context.Context, q LogQuery, offset, limit int) ([]LogEntry, int, error) {
	var out logAnswer
	if err := c.Call(ctx, "SYNO.Core.SyslogClient.Log", 1, "list", q.params(offset, limit), &out); err != nil {
		return nil, 0, err
	}
	if out.Total == nil || out.Items == nil {
		return nil, 0, fmt.Errorf("SYNO.Core.SyslogClient.Log.list: the answer has no total or items")
	}
	return *out.Items, *out.Total, nil
}

// Logs reads the lines that match q, the newest first, a page at a time.
// It returns the number of matching lines DSM reported, and stops early,
// returning what it read with the error, when ctx ends or a page fails.
func (c *Client) Logs(ctx context.Context, q LogQuery) ([]LogEntry, int, error) {
	var all []LogEntry
	total := -1
	for offset := 0; total < 0 || offset < total; {
		page, t, err := c.logPage(ctx, q, offset, LogPage)
		if err != nil {
			return all, max(total, len(all)), err
		}
		total = t
		all = append(all, page...)
		if len(page) == 0 {
			break
		}
		offset += len(page)
	}
	return all, total, nil
}

// OldestLog returns the time of the oldest line of a log type, which tells
// how far back the log goes, or "" when the log is empty.
func (c *Client) OldestLog(ctx context.Context, logType string) (string, error) {
	q := LogQuery{Type: logType}
	_, total, err := c.logPage(ctx, q, 0, 1)
	if err != nil || total == 0 {
		return "", err
	}
	page, _, err := c.logPage(ctx, q, total-1, 1)
	if err != nil || len(page) == 0 {
		return "", err
	}
	return page[0].Time, nil
}

// LoginAlert is a sign-in that Security Advisor found unusual
// (SYNO.SecurityAdvisor.LoginActivity list), such as one from a new
// country. The session token in the answer is left out.
type LoginAlert struct {
	Time     string `json:"create_time"`
	Severity string `json:"severity"`
	User     string `json:"user"`
	// Kind is like "abnormal_login".
	Kind string `json:"str_id"`
	Args struct {
		IP          string  `json:"ip"`
		CountryCode string  `json:"country_code"`
		City        string  `json:"city"`
		Subdivision string  `json:"subdivision"`
		Latitude    float64 `json:"latitude"`
		Longitude   float64 `json:"longitude"`
		Protocol    string  `json:"protocol"`
		// UserAgent is sent by the client, so it is untrusted input.
		UserAgent string `json:"user_agent"`
	} `json:"str_args"`
}

// LoginAlerts lists the unusual sign-ins Security Advisor recorded, the
// newest first.
func (c *Client) LoginAlerts(ctx context.Context) ([]LoginAlert, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.SecurityAdvisor.LoginActivity", 1, "list", allItems, &raw); err != nil {
		return nil, err
	}
	return listOf[LoginAlert]("SYNO.SecurityAdvisor.LoginActivity", "list", raw, "items")
}

// Connection is one entry of SYNO.Core.CurrentConnection list: a client
// connected now or recently. The device ID ("did") and process ID are left
// out.
type Connection struct {
	// Who is the user. It is a local user, as far as seen, but is masked
	// like any user name in a log.
	Who string `json:"who"`
	// From is the client address, which can be "host(address)".
	From string `json:"from"`
	// Type is like "SMB3" or "HTTP/HTTPS", and Protocol like "SMB".
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
	// Descr is what the client uses, like a shared folder or
	// "DiskStation Manager".
	Descr    string `json:"descr"`
	Location string `json:"location"`
	// Time is the last activity, like "2026/11/29 11:19:49".
	Time      string `json:"time"`
	FirstTime string `json:"first_login_time"`
	// Connected is whether the client is connected now; the list holds
	// recent ones too.
	Connected bool `json:"is_current_connected"`
	// UserAgent is sent by the client, so it is untrusted input.
	UserAgent string `json:"user_agent"`
}

// Connections lists the clients connected now or recently.
func (c *Client) Connections(ctx context.Context) ([]Connection, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, "SYNO.Core.CurrentConnection", 1, "list", allItems, &raw); err != nil {
		return nil, err
	}
	return listOf[Connection]("SYNO.Core.CurrentConnection", "list", raw, "items")
}
