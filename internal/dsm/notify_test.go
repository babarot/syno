package dsm

import (
	"context"
	"testing"
)

func TestNotifications(t *testing.T) {
	srv := serveData(t, `{"admingrpsetmtime":"1","newestMsgTime":1795884162,"total":2,"items":[
		{"bindEvt":true,"className":"","hasMail":true,"isEncoded":true,"level":"NOTIFICATION_WARN","mailType":"html",
		 "msg":["{\"%VOLUME_ID%\":\"1\"}"],"notifyId":1,"tag":"","time":1795884162,"title":"DataVolumeLowCapacity"},
		{"className":"SYNO.SDS.PkgManApp.Instance","isEncoded":false,"level":"NOTIFICATION_INFO",
		 "msg":["{\"%PKG_NAME%\":\"PHP 7.4\"}"],"time":1795789277,"title":"PkgMgr_UpgradedPkg"}]}`,
		func(f map[string][]string) {
			if f["method"][0] != "notify" || f["action"][0] != "load" {
				t.Errorf("form = %v", f)
			}
		})
	ns, err := NewInsecure(srv.URL).Notifications(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(ns) != 2 || ns[0].Title != "DataVolumeLowCapacity" || ns[0].Time != 1795884162 || len(ns[0].Msg) != 1 || ns[1].ClassName != "SYNO.SDS.PkgManApp.Instance" {
		t.Errorf("got %+v", ns)
	}
}

func TestNotificationsRequireItems(t *testing.T) {
	srv := serveData(t, `{"total":0}`, nil)
	if _, err := NewInsecure(srv.URL).Notifications(context.Background()); err == nil {
		t.Error("no error without items, which would read as no notifications")
	}
}

func TestNotificationTemplates(t *testing.T) {
	srv := serveData(t, `{"DataVolumeLowCapacity":{"level":"NOTIFICATION_WARN","msg":"Volume %VOLUME_ID% is low.","title":"Storage"}}`,
		func(f map[string][]string) {
			if f["pkgName"][0] != "dsm" || f["lang"][0] != "enu" {
				t.Errorf("form = %v", f)
			}
		})
	tbl, err := NewInsecure(srv.URL).NotificationTemplates(context.Background(), "dsm")
	if err != nil {
		t.Fatal(err)
	}
	if tbl["DataVolumeLowCapacity"].Title != "Storage" || tbl["DataVolumeLowCapacity"].Msg != "Volume %VOLUME_ID% is low." {
		t.Errorf("got %+v", tbl)
	}
}
