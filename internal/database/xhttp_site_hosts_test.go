package database

import (
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestBackfillXHTTPSiteHostFingerprints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x-ui.db")
	if err := InitDB(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseDB() })

	inbound := model.Inbound{Protocol: model.VLESS, Port: 10443, Tag: "xhttp-test"}
	if err := GetDB().Create(&inbound).Error; err != nil {
		t.Fatal(err)
	}
	rows := []model.Host{
		{GroupId: "xhttp-site-empty", Security: "tls"},
		{GroupId: "xhttp-site-null", Security: "tls"},
		{GroupId: "xhttp-site-manual", Security: "tls", Fingerprint: "safari"},
		{GroupId: "ordinary", Security: "tls"},
	}
	for i := range rows {
		rows[i].InboundId = inbound.Id
	}
	if err := GetDB().Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if err := GetDB().Model(&rows[1]).UpdateColumn("fingerprint", nil).Error; err != nil {
		t.Fatal(err)
	}

	if err := InitDB(path); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"firefox", "firefox", "safari", ""} {
		var saved model.Host
		if err := GetDB().First(&saved, rows[i].Id).Error; err != nil {
			t.Fatal(err)
		}
		if saved.Fingerprint != want {
			t.Errorf("host %s fingerprint = %q, want %q", saved.GroupId, saved.Fingerprint, want)
		}
	}
}
