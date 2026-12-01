package dsm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// serveLog answers SyslogClient.Log list with n lines, numbered from the
// newest, honoring offset and limit as DSM does.
func serveLog(t *testing.T, n int) (*httptest.Server, *[]map[string][]string) {
	t.Helper()
	var forms []map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		forms = append(forms, r.PostForm)
		offset, _ := strconv.Atoi(r.PostForm.Get("offset"))
		limit, _ := strconv.Atoi(r.PostForm.Get("limit"))
		var items []string
		for i := offset; i < min(offset+limit, n); i++ {
			items = append(items, fmt.Sprintf(`{"time":"line %d","level":"info","logtype":"Connection","who":"SYSTEM","descr":"x"}`, i))
		}
		fmt.Fprintf(w, `{"success":true,"data":{"total":%d,"infoCount":%d,"items":[%s]}}`, n, n, strings.Join(items, ","))
	}))
	t.Cleanup(srv.Close)
	return srv, &forms
}

func TestLogsPages(t *testing.T) {
	srv, forms := serveLog(t, 2*LogPage+5)
	from := time.Unix(1795791600, 0)
	es, total, err := NewInsecure(srv.URL).Logs(context.Background(), LogQuery{Type: "connection", From: from, Keyword: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2*LogPage+5 || len(es) != total {
		t.Fatalf("got %d of %d lines", len(es), total)
	}
	if es[0].Time != "line 0" || es[len(es)-1].Time != fmt.Sprintf("line %d", total-1) {
		t.Errorf("first %q, last %q", es[0].Time, es[len(es)-1].Time)
	}
	if len(*forms) != 3 {
		t.Errorf("made %d calls, want 3", len(*forms))
	}
	f := (*forms)[1]
	if f["offset"][0] != strconv.Itoa(LogPage) || f["logtype"][0] != "connection" || f["date_from"][0] != "1795791600" || f["keyword"][0] != "alice" {
		t.Errorf("second page form = %v", f)
	}
	if _, ok := f["date_to"]; ok {
		t.Errorf("date_to sent without an end: %v", f)
	}
}

func TestLogsStopsWhenContextEnds(t *testing.T) {
	srv, _ := serveLog(t, 3*LogPage)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	es, _, err := NewInsecure(srv.URL).Logs(ctx, LogQuery{Type: "connection"})
	if err == nil || len(es) != 0 {
		t.Errorf("got %d lines, %v; want an error", len(es), err)
	}
}

func TestOldestLog(t *testing.T) {
	srv, forms := serveLog(t, 42)
	got, err := NewInsecure(srv.URL).OldestLog(context.Background(), "system")
	if err != nil {
		t.Fatal(err)
	}
	if got != "line 41" {
		t.Errorf("got %q", got)
	}
	if last := (*forms)[len(*forms)-1]; last["offset"][0] != "41" || last["logtype"][0] != "system" {
		t.Errorf("form = %v", last)
	}
}

func TestOldestLogEmpty(t *testing.T) {
	srv, _ := serveLog(t, 0)
	if got, err := NewInsecure(srv.URL).OldestLog(context.Background(), "system"); err != nil || got != "" {
		t.Errorf("got %q, %v", got, err)
	}
}
