// Package notify turns the notifications of DSM's notification center into
// text, hiding the values that someone other than DSM or the NAS's
// administrators could have chosen.
//
// A notification holds the key of a message template, such as
// "DataVolumeLowCapacity", and the values for its placeholders, such as
// {"%VOLUME_ID%": "1"}. The templates come from SYNO.Core.DSMNotify.Strings,
// one table for DSM and one for each package. Only placeholders known to
// carry values that DSM makes (dates, sizes, IDs, versions, addresses) or
// names an administrator gives (volumes, pools, packages, containers) are
// shown, only for the tables checked against a real NAS, and only when the
// value has the shape of its kind. Any other value becomes [X], since a
// script or a third-party package can put any text in a notification.
//
// This keeps out text typed by outsiders, such as a name at a sign-in page,
// and the text of programs that notify under their own keys. A program on
// the NAS that deliberately notifies under one of DSM's keys can still put a
// short line where an administrator's name goes, since names have no fixed
// shape; such a program could also rewrite the logs, which syno cannot
// guard against either.
package notify

import (
	"encoding/json"
	"html"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Template is one message of a table of SYNO.Core.DSMNotify.Strings.
type Template struct {
	// Title is the category, like "Storage", or an i18n key such as
	// "dsmnotify:system_event".
	Title string `json:"title"`
	// Msg is the text with placeholders, like
	// "Volume %VOLUME_ID% on %HOSTNAME% is running out of available capacity.".
	// It may hold HTML links.
	Msg   string `json:"msg"`
	Level string `json:"level"`
}

// Table maps message keys to templates.
type Table map[string]Template

// Masked replaces a value that is not shown.
const Masked = "[X]"

// Unrendered replaces the text of a notification that has no template or
// whose values cannot be read.
const Unrendered = "(unrendered notification)"

// Unknown replaces a key, level or category that is not known to be safe
// to show.
const Unknown = "(unknown)"

// system holds the placeholders whose values DSM makes in every table
// checked: dates, sizes, counts, IDs, versions, host names and addresses.
var system = set(
	"DATE", "TIME", "HOSTNAME", "OSNAME", "DISKSTATION", "HA_HOSTNAME", "ORI_HOSTNAME", "PRODUCT_NAME",
	"HOST_SN", "HA_LOCAL_HOST_SN", "HA_REMOTE_HOST_SN", "SYSTEM_ID",
	"IP", "IP_ADDR", "CLIENT_IP", "EXTERNAL_IP", "HTTP_URL", "HTTPS_URL", "PORT", "LAN", "IFNAME",
	"NEW_VERSION", "REQUIRED_VER", "PKG_VER", "PKG_VERSION", "TARGET_DSM_VERSION", "REQUIRED_OSNAME",
	"COUNTDOWN_MINUTE", "THRESHOLD", "USAGE", "PERCENT", "FREE_SPACE", "VOLUME_SIZE", "SIZE",
	"MIN_SIZE_MB", "AVAIL_SIZE_MB", "TEMP_VOLUME_SIZE", "TOTAL_DISK", "DISK_NUMBER", "PKG_NUM",
	"PARTITION_NUMBER", "PARTITION_NUM", "DISK_LIFE", "DISK_LIFE_MONTH_VALUE", "DISK_LIFE_MONTH_UNIT",
	"DISK_STATUS", "RAID_TYPE", "SEV", "STATUS", "TIME_RANGE", "TOLERNCE",
	"VOLUME_ID", "VOLUME_ID_ENCODED", "POOL_ID", "DISK_ID", "EUNIT_ID", "EBOX_ID", "RAID_ID", "SSD_ID",
	"CACHE_ID", "SPACE_ID", "FANID", "FAN_ID", "POWERID", "MOD_ID", "LINK_ID", "CONTROLLOR_ID",
	// Names an administrator gives.
	"POOL_NAME", "VOLUME_NAME", "DISK_NAME", "REPLACED_DISK_NAME", "AGE_DISK_NAME", "ACTIVE_DISK",
	"DISK_LIST", "POOL_LIST", "VOLUME_LIST", "VOLUME_PATH", "TEMP_VOLUME", "CACHE_NAME",
	"SHARED_CACHE_NAME", "SPACE_NAME", "PKG_NAME", "PKG_ID", "PACKAGE_LIST", "DEP_PKGS", "DEP_PKG",
	"CONFLICT_PKG", "REPAIRED_PKGS", "STARTED_PKGS", "SHARE", "SHARE_NAME", "CONTAINER_NAME",
	"APP", "APP_INSTANCE", "SERVICE", "REQUIRED_SERVICE", "NTP_SERVER", "DDNS_HOST_NAME",
	"CMS_SERVER", "CLUSTERNAME",
)

// verified holds, for each table checked against a real NAS, the
// placeholders shown in addition to system ones. A table that is not here
// shows none of its values.
var verified = map[string]map[string]bool{
	"dsm": {},
	// %1% and %NAME% are the names of containers, images and projects.
	"ContainerManager": set("1", "NAME", "IMAGE", "CONTAINERS_COUNT", "DDSM"),
	// The task, its type and where it backs up to, all set by an
	// administrator. %RESTORE_DATA% is left out: its shape is not known.
	"HyperBackup": set("TASK_TYPE", "TASK_NAME", "TARGET_ID", "SHARE_NAME", "REPO_PATH"),
}

// users holds the placeholders whose value is a user name, shown only when
// it is a local user.
var users = set("USER_NAME", "USERNAME")

// links holds the placeholders that wrap a part of the text in an HTML
// link. They are dropped.
var links = set("PRE_APP_LINK", "POST_APP_LINK", "LINK_BEGIN", "LINK_END", "LINK_START", "HYPERLINK_HEAD", "HYPERLINK_TAIL")

// i18n names the DSM text keys that values refer to, such as the "%_POOL%"
// in "%_POOL% 1". A key not here is shown as it is.
var i18n = map[string]string{
	"dsm:volume:volume_storage_pool": "Storage Pool",
	"dsm:volume:volume_disk":         "Drive",
	"dsm:volume:volume":              "Volume",
	"dsmnotify:system_event":         "System",
}

func set(keys ...string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// Masker decides how a user name in a value is shown.
type Masker interface {
	User(name string) string
}

// Options control what Render hides. With Mask off, every value is shown
// as it is, which is for a person at a terminal only.
type Options struct {
	Mask  bool
	Users Masker
}

// Notification is a notification as Render reads it.
type Notification struct {
	Key   string
	Level string
	// Msg is the notification's "msg": one JSON object of placeholder
	// values, as far as seen, whatever its "isEncoded" says.
	Msg []string
}

// Rendered is a notification turned into text.
type Rendered struct {
	// Key is the template key, or Unknown when no table has it, since the
	// key of a notification from a script can be any text.
	Key string
	// Category is the template's title, like "Storage".
	Category string
	// Level is "error", "warn" or "info", another level DSM uses as it is
	// when it looks like an identifier, or Unknown.
	Level   string
	Message string
	// Params are the placeholder values, hidden the same way as in Message.
	Params map[string]string
	// Table is the table the template came from, like "dsm".
	Table string
}

var (
	placeholder = regexp.MustCompile(`%([A-Za-z0-9_]+)%`)
	tag         = regexp.MustCompile(`<[^>]*>`)
	identifier  = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
)

// Level turns DSM's level into "error", "warn" or "info". Another level is
// kept when it looks like an identifier, so that it is not dropped, and is
// Unknown otherwise.
func Level(l string) string {
	switch l {
	case "NOTIFICATION_ERROR":
		return "error"
	case "NOTIFICATION_WARN":
		return "warn"
	case "NOTIFICATION_INFO":
		return "info"
	}
	if identifier.MatchString(l) {
		return l
	}
	return Unknown
}

// Find looks key up in the tables in the order given, returning the table's
// name with the template.
func Find(key string, names []string, tables map[string]Table) (string, Template, bool) {
	for _, name := range names {
		if t, ok := tables[name][key]; ok {
			return name, t, true
		}
	}
	return "", Template{}, false
}

// Render turns a notification into text with the template found in tables,
// searched in the order of names.
func Render(n Notification, names []string, tables map[string]Table, opts Options) Rendered {
	r := Rendered{Level: Level(n.Level)}
	table, tpl, found := Find(n.Key, names, tables)
	params, readable := readParams(n.Msg)

	if !found {
		r.Key, r.Category, r.Message = Unknown, Unknown, Unrendered
		if !opts.Mask {
			r.Key = n.Key
			r.Message = strings.Join(n.Msg, " ")
		}
		return r
	}
	r.Key, r.Table = n.Key, table
	r.Category = tpl.Title
	if name, ok := i18n[tpl.Title]; ok {
		r.Category = name
	}
	if !readable {
		r.Message = Unrendered
		if !opts.Mask {
			r.Message = strings.Join(n.Msg, " ")
		}
		return r
	}

	shown := func(name string) string {
		v, ok := params["%"+name+"%"]
		switch {
		case links[name]:
			return ""
		case !ok:
			return Masked
		case !opts.Mask:
			return resolve(v, params, false)
		case users[name]:
			if opts.Users != nil {
				return opts.Users.User(v)
			}
			return Masked
		case allowed(table, name):
			v = resolve(v, params, true)
			if !fits(name, v) {
				return Masked
			}
			return v
		default:
			return Masked
		}
	}

	// Params holds the placeholders of the template only: the names in the
	// notification itself are as untrusted as its values.
	r.Params = map[string]string{}
	for _, m := range placeholder.FindAllStringSubmatch(tpl.Msg, -1) {
		if name := m[1]; !links[name] {
			r.Params[name] = shown(name)
		}
	}

	msg := placeholder.ReplaceAllStringFunc(tpl.Msg, func(m string) string {
		return shown(m[1 : len(m)-1])
	})
	msg = html.UnescapeString(tag.ReplaceAllString(msg, ""))
	r.Message = strings.Join(strings.Fields(msg), " ")
	return r
}

func allowed(table, name string) bool {
	extra, ok := verified[table]
	return ok && (system[name] || extra[name])
}

// Shapes of the values whose form is fixed. A value of one of these
// placeholders is shown only when it has the shape, so that a notification
// sent under DSM's key by a script cannot put text in it. The other
// allowed placeholders are names an administrator gives, which have no
// fixed shape and are checked only by fitsName.
var (
	date     = regexp.MustCompile(`^\d{4}-\d{1,2}-\d{1,2}$`)
	clock    = regexp.MustCompile(`^\d{1,2}:\d{2}(:\d{2})?$`)
	number   = regexp.MustCompile(`^-?\d+(\.\d+)?%?$`)
	hostname = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,252}$`)
	version  = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,32}( [A-Za-z0-9._+-]{1,32}){0,3}$`)
	urlShape = regexp.MustCompile(`^https?://[^\s<>"]{1,300}$`)
)

var shapes = map[string]func(string) bool{
	"DATE": date.MatchString, "TIME": clock.MatchString,
	"HOSTNAME": hostname.MatchString, "DISKSTATION": hostname.MatchString, "HA_HOSTNAME": hostname.MatchString,
	"ORI_HOSTNAME": hostname.MatchString, "OSNAME": hostname.MatchString,
	"IP": isAddr, "IP_ADDR": isAddr, "CLIENT_IP": isAddr, "EXTERNAL_IP": isAddr,
	"HTTP_URL": urlShape.MatchString, "HTTPS_URL": urlShape.MatchString,
	"NEW_VERSION": isVersion, "REQUIRED_VER": isVersion, "PKG_VER": isVersion,
	"PKG_VERSION": isVersion, "TARGET_DSM_VERSION": isVersion,
}

var digit = regexp.MustCompile(`\d`)

// isVersion accepts "7.2.2-72806" or "DSM 7.2.2-72806 Update 11", which
// always hold a digit, and not words alone.
func isVersion(s string) bool { return version.MatchString(s) && digit.MatchString(s) }

func init() {
	for _, n := range []string{
		"PORT", "COUNTDOWN_MINUTE", "THRESHOLD", "USAGE", "PERCENT", "FREE_SPACE", "VOLUME_SIZE", "SIZE",
		"MIN_SIZE_MB", "AVAIL_SIZE_MB", "TEMP_VOLUME_SIZE", "TOTAL_DISK", "DISK_NUMBER", "PKG_NUM",
		"PARTITION_NUMBER", "PARTITION_NUM", "DISK_LIFE", "DISK_LIFE_MONTH_VALUE", "VOLUME_ID",
		"VOLUME_ID_ENCODED", "POOL_ID", "DISK_ID", "EUNIT_ID", "EBOX_ID", "RAID_ID", "SSD_ID", "CACHE_ID",
		"SPACE_ID", "FANID", "FAN_ID", "POWERID", "MOD_ID", "LINK_ID", "CONTROLLOR_ID", "CONTAINERS_COUNT",
	} {
		shapes[n] = number.MatchString
	}
}

func isAddr(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}

// fitsName reports whether a value can be a name an administrator gave: a
// single line of at most 128 characters.
func fitsName(s string) bool {
	if len([]rune(s)) > 128 {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// fits reports whether the value of an allowed placeholder has the shape
// its kind requires.
func fits(name, v string) bool {
	if shape, ok := shapes[name]; ok {
		return shape(v)
	}
	return fitsName(v)
}

// readParams reads the placeholder values of a notification, which DSM
// writes as one JSON object of strings.
func readParams(msg []string) (map[string]string, bool) {
	if len(msg) != 1 {
		return nil, false
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(msg[0]), &raw); err != nil {
		return nil, false
	}
	params := make(map[string]string, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			continue
		}
		params[k] = s
	}
	return params, true
}

// resolve replaces the references to text keys in a value, like the
// "%_POOL%" in "%_POOL% 1" whose own value is "dsm:volume:volume_storage_pool".
// When masking, a reference is named only when its value is a text key in
// i18n, and is Masked otherwise, since the value it points to is as
// untrusted as any other.
func resolve(v string, params map[string]string, mask bool) string {
	return placeholder.ReplaceAllStringFunc(v, func(m string) string {
		key, ok := params[m]
		if name, known := i18n[key]; ok && known {
			return name
		}
		switch {
		case !mask && ok:
			return key
		case !mask:
			return m
		default:
			return Masked
		}
	})
}

// LoadTables reads DSM's templates, then those of the packages one by one
// until every key is found. load reads the table of "dsm" or a package by
// its ID, and packages lists the IDs of the installed packages, which is
// called only when DSM's table lacks a key. It returns the tables, the
// order to search them in, and the tables that could not be read.
func LoadTables(keys []string, load func(pkg string) (Table, error), packages func() ([]string, error)) (map[string]Table, []string, []string) {
	tables := map[string]Table{}
	var names, errs []string
	add := func(pkg string) {
		t, err := load(pkg)
		if err != nil {
			errs = append(errs, err.Error())
			return
		}
		tables[pkg] = t
		names = append(names, pkg)
	}
	missing := func() bool {
		for _, k := range keys {
			if _, _, ok := Find(k, names, tables); !ok {
				return true
			}
		}
		return false
	}

	add("dsm")
	if !missing() {
		return tables, names, errs
	}
	ids, err := packages()
	if err != nil {
		errs = append(errs, err.Error())
		return tables, names, errs
	}
	ids = append([]string(nil), ids...)
	sort.Strings(ids)
	for _, id := range ids {
		add(id)
		if !missing() {
			break
		}
	}
	return tables, names, errs
}
