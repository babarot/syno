package dsm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/babarot/syno/internal/notify"
)

// Notification is one notification of DSM's notification center, as
// SYNO.Core.DSMNotify notify with action=load returns it.
type Notification struct {
	// Time is in UNIX seconds.
	Time int64 `json:"time"`
	// Level is like "NOTIFICATION_ERROR".
	Level string `json:"level"`
	// Title is the key of the message template, like
	// "DataVolumeLowCapacity". For a notification from a script it can be
	// any text.
	Title     string `json:"title"`
	ClassName string `json:"className"`
	// Msg holds one JSON object of placeholder values, as far as seen.
	Msg []string `json:"msg"`
}

// Notifications returns the notifications the notification center keeps,
// the newest first. DSM keeps only the latest ones (30 on DSM 7.2.2) and
// ignores offset and limit. Reading them does not mark them read: DSM keeps
// that in the user setting SYNO.SDS.DSMNotify.Tray.lastRead, which its web
// UI writes when the tray is opened, and which stayed unchanged when
// notifications were read here while one was unread (DSM 7.2.2).
func (c *Client) Notifications(ctx context.Context) ([]Notification, error) {
	var raw json.RawMessage
	params := url.Values{"action": {"load"}}
	if err := c.Call(ctx, "SYNO.Core.DSMNotify", 1, "notify", params, &raw); err != nil {
		return nil, err
	}
	return listOf[Notification]("SYNO.Core.DSMNotify", "notify", raw, "items")
}

// NotificationTemplates returns the English message templates of DSM
// ("dsm") or of a package, by its ID. A package without notifications
// answers an empty table.
func (c *Client) NotificationTemplates(ctx context.Context, pkg string) (notify.Table, error) {
	var t notify.Table
	params := url.Values{"pkgName": {pkg}, "lang": {"enu"}}
	if err := c.Call(ctx, "SYNO.Core.DSMNotify.Strings", 1, "get", params, &t); err != nil {
		return nil, fmt.Errorf("templates of %s: %w", pkg, err)
	}
	return t, nil
}
