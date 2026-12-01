package dsm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// SecurityRule is the result of one check of Security Advisor, from
// SYNO.Core.SecurityScan.Status rule_get.
type SecurityRule struct {
	// ID is like "ruleDB.User.Availability.disable_admin".
	ID       string `json:"id"`
	Category string `json:"category"`
	// Severity is like "risk", "warning" or "info".
	Severity string `json:"severity"`
	// Status is "pass" when the check found nothing, as far as seen.
	Status string `json:"status"`
}

// SecurityRules returns the result of each enabled check of the last
// Security Advisor scan. Only version 1 answers; the latest version fails
// with code 1300. This is the call DSM's Security Advisor page makes.
func (c *Client) SecurityRules(ctx context.Context) ([]SecurityRule, error) {
	var out struct {
		Items *map[string]SecurityRule `json:"items"`
	}
	params := url.Values{"items": {`"ALL"`}}
	if err := c.Call(ctx, "SYNO.Core.SecurityScan.Status", 1, "rule_get", params, &out); err != nil {
		return nil, err
	}
	if out.Items == nil {
		return nil, fmt.Errorf("SYNO.Core.SecurityScan.Status.rule_get: the answer has no %q", "items")
	}
	rules := make([]SecurityRule, 0, len(*out.Items))
	for id, r := range *out.Items {
		if r.ID == "" {
			r.ID = id
		}
		rules = append(rules, r)
	}
	return rules, nil
}

// SecurityChecklist is the checklist Security Advisor scans with: "home",
// "company" or "custom".
func (c *Client) SecurityChecklist(ctx context.Context) (string, error) {
	var out struct {
		Group *string `json:"defaultGroup"`
	}
	if err := c.Call(ctx, "SYNO.Core.SecurityScan.Conf", 1, "get", nil, &out); err != nil {
		return "", err
	}
	if out.Group == nil {
		return "", fmt.Errorf("SYNO.Core.SecurityScan.Conf.get: the answer has no %q", "defaultGroup")
	}
	return *out.Group, nil
}

// SecurityChecklistRule is one check of a Security Advisor checklist.
type SecurityChecklistRule struct {
	ID       string `json:"id"`
	Enabled  bool   `json:"enabled"`
	Severity string `json:"severity"`
}

// SecurityChecklistRules lists the checks of a checklist with whether each
// is enabled in it.
func (c *Client) SecurityChecklistRules(ctx context.Context, group string) ([]SecurityChecklistRule, error) {
	var raw json.RawMessage
	params := url.Values{"argGroup": {group}}
	if err := c.Call(ctx, "SYNO.Core.SecurityScan.Conf", 1, "group_enum", params, &raw); err != nil {
		return nil, err
	}
	return listOf[SecurityChecklistRule]("SYNO.Core.SecurityScan.Conf", "group_enum", raw, "items")
}

// MailNotification reports whether mail notification is on, and how many
// notification profiles send mail to an address. The addresses themselves
// are counted, not kept.
func (c *Client) MailNotification(ctx context.Context) (on bool, recipients int, err error) {
	var conf struct {
		Enabled *bool `json:"enable_mail"`
	}
	if err := c.Call(ctx, "SYNO.Core.Notification.Mail.Conf", 2, "get", nil, &conf); err != nil {
		return false, 0, err
	}
	if conf.Enabled == nil {
		return false, 0, fmt.Errorf("SYNO.Core.Notification.Mail.Conf.get: the answer has no %q", "enable_mail")
	}
	var profiles struct {
		Profiles *[]struct {
			// TargetType is like "sa_mail" or "pushservice".
			TargetType string `json:"target_type"`
			Target     struct {
				Mail string `json:"mail"`
			} `json:"target_config"`
		} `json:"profiles"`
	}
	if err := c.Call(ctx, "SYNO.Core.Notification.Advance.FilterSettings.Profile", 1, "list", nil, &profiles); err != nil {
		return false, 0, err
	}
	if profiles.Profiles == nil {
		return false, 0, fmt.Errorf("SYNO.Core.Notification.Advance.FilterSettings.Profile.list: the answer has no %q", "profiles")
	}
	for _, p := range *profiles.Profiles {
		if strings.Contains(p.TargetType, "mail") && strings.TrimSpace(p.Target.Mail) != "" {
			recipients++
		}
	}
	return *conf.Enabled, recipients, nil
}

// PushNotification reports whether push notification is on and how many
// devices are paired. The devices' names and IDs are left out.
func (c *Client) PushNotification(ctx context.Context) (on bool, devices int, err error) {
	var conf struct {
		Enabled *bool `json:"mobile_enable"`
	}
	if err := c.Call(ctx, "SYNO.Core.Notification.Push.Conf", 1, "get", nil, &conf); err != nil {
		return false, 0, err
	}
	if conf.Enabled == nil {
		return false, 0, fmt.Errorf("SYNO.Core.Notification.Push.Conf.get: the answer has no %q", "mobile_enable")
	}
	var list struct {
		List *[]json.RawMessage `json:"list"`
	}
	if err := c.Call(ctx, "SYNO.Core.Notification.Push.Mobile", 2, "list", nil, &list); err != nil {
		return false, 0, err
	}
	if list.List == nil {
		return false, 0, fmt.Errorf("SYNO.Core.Notification.Push.Mobile.list: the answer has no %q", "list")
	}
	return *conf.Enabled, len(*list.List), nil
}

// WebhookNotification returns how many webhook providers are set up.
func (c *Client) WebhookNotification(ctx context.Context) (int, error) {
	var out struct {
		Count *int `json:"count"`
	}
	if err := c.Call(ctx, "SYNO.Core.Notification.Push.Webhook.Provider", 2, "list", nil, &out); err != nil {
		return 0, err
	}
	if out.Count == nil {
		return 0, fmt.Errorf("SYNO.Core.Notification.Push.Webhook.Provider.list: the answer has no %q", "count")
	}
	return *out.Count, nil
}

// SMSNotification reports whether SMS notification is on and how many
// numbers it sends to. The numbers, the provider and its account are left
// out.
func (c *Client) SMSNotification(ctx context.Context) (on bool, numbers int, err error) {
	var out struct {
		Enabled *bool             `json:"enable_sms"`
		Phones  []json.RawMessage `json:"phone_info"`
	}
	if err := c.Call(ctx, "SYNO.Core.Notification.SMS.Conf", 2, "get", nil, &out); err != nil {
		return false, 0, err
	}
	if out.Enabled == nil {
		return false, 0, fmt.Errorf("SYNO.Core.Notification.SMS.Conf.get: the answer has no %q", "enable_sms")
	}
	return *out.Enabled, len(out.Phones), nil
}

// UPS is the state of the UPS DSM watches. The SNMP community and keys in
// the same answer are left out.
type UPS struct {
	Enabled bool `json:"enable"`
	// Mode is like "SLAVE" (USB or SNMP UPS) or a network UPS mode.
	Mode string `json:"mode"`
	// Status is like "usb_ups_status_unknown" when none is connected. The
	// values while on battery have not been seen.
	Status string `json:"status"`
	// Charge is the battery in percent, nil when DSM does not say.
	Charge       *int `json:"charge"`
	Runtime      int  `json:"runtime"`
	USBConnected bool `json:"usb_ups_connect"`
}

// UPS returns the UPS state.
func (c *Client) UPS(ctx context.Context) (*UPS, error) {
	var out struct {
		UPS
		Enabled *bool `json:"enable"`
	}
	if err := c.Call(ctx, "SYNO.Core.ExternalDevice.UPS", 1, "get", nil, &out); err != nil {
		return nil, err
	}
	if out.Enabled == nil {
		return nil, fmt.Errorf("SYNO.Core.ExternalDevice.UPS.get: the answer has no %q", "enable")
	}
	u := out.UPS
	u.Enabled = *out.Enabled
	return &u, nil
}
