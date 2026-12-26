package service

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xhttpsite"
)

func siteFixture(t *testing.T) (*InboundService, *xhttpsite.Config, string) {
	t.Helper()
	setupBulkDB(t)
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	pair := server.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for path, block := range map[string]*pem.Block{certFile: {Type: "CERTIFICATE", Bytes: pair.Certificate[0]}, keyFile: {Type: "PRIVATE KEY", Bytes: key}} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var effective xhttpsite.Config
	original := applySiteConfig
	applySiteConfig = func(cfg xhttpsite.Config) error { effective = cfg; return nil }
	t.Cleanup(func() { applySiteConfig = original })
	return &InboundService{}, &effective, fmt.Sprintf(`{"network":"xhttp","security":"tls","tlsSettings":{"serverName":"example.com","certificates":[{"certificateFile":%q,"keyFile":%q}]},"xhttpSettings":{"path":"/media/live/","host":"example.com","mode":"packet-up"}}`, certFile, keyFile)
}

func TestXHTTPSiteFormerProxy(t *testing.T) {
	siteFixture(t)
	root := t.TempDir()
	const stream = `{"network":"xhttp","security":"none","sockopt":{"acceptProxyProtocol":true},"xhttpSettings":{"acceptProxyProtocol":true,"host":"example.com","path":"/media/live/","mode":"packet-up"}}`
	ib := &model.Inbound{Id: 42, Enable: true, Protocol: model.VLESS, Listen: "127.0.0.1", Port: 10443, StreamSettings: stream}
	var info siteInfo
	if err := info.connect(ib, "create", "cinema", root); err == nil || ib.SiteState != "" {
		t.Fatal("missing certificate must leave the inbound untouched")
	}
	cert := filepath.Join(root, "example.com", "fullchain.pem")
	key := filepath.Join(root, "example.com", "privkey.pem")
	writeDomainTestKeyPair(t, cert, key, "example.com", time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	ib.Listen = "0.0.0.0"
	if err := info.connect(ib, "create", "cinema", root); !errors.Is(err, errSiteInvalid) {
		t.Fatal("public plaintext listener accepted")
	}
	ib.Listen = "127.0.0.1"
	if err := info.connect(ib, "create", "cinema", root); err != nil {
		t.Fatal(err)
	}
	cfg := info.config()
	if strings.Contains(ib.StreamSettings, "acceptProxyProtocol") {
		t.Fatal("site backend still expects a PROXY header")
	}
	if cfg.CertFile != cert || cfg.KeyFile != key || len(cfg.Routes) != 1 || cfg.Routes[0].Path != "/media/live/" {
		t.Fatalf("unexpected site config: %+v", cfg)
	}
	if err := info.change(ib, "detach", ""); err != nil || ib.StreamSettings != stream || ib.Port != 10443 {
		t.Fatalf("failed to restore original listener: %v", err)
	}
}

func TestXHTTPSiteCreateFromLegacyInbound(t *testing.T) {
	svc, cfg, stream := siteFixture(t)
	stream = strings.Replace(stream, `"serverName":"example.com"`, `"serverName":" "`, 1)
	var stored map[string]any
	if err := json.Unmarshal([]byte(stream), &stored); err != nil {
		t.Fatal(err)
	}
	tls := stored["tlsSettings"].(map[string]any)
	certs := tls["certificates"].([]any)
	caFile := certs[0].(map[string]any)["certificateFile"]
	tls["certificates"] = append([]any{map[string]any{"usage": "verify", "certificateFile": caFile}}, certs...)
	encoded, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	stream = string(encoded)
	existing, _, err := svc.AddInbound(&model.Inbound{
		Enable: true, Protocol: model.VLESS, Listen: "0.0.0.0", Port: 24551,
		Settings: `{"clients":[],"decryption":"none"}`, StreamSettings: stream,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := existing.Id
	tag := existing.Tag
	manual := model.Host{InboundId: id, GroupId: "before-site", Address: "example.com", Port: 443, Security: "tls", Sni: "example.com", Path: "/media/live/", Fingerprint: "firefox"}
	if err := database.GetDB().Create(&manual).Error; err != nil {
		t.Fatal(err)
	}
	existing.SiteAction = "create"
	existing.SiteTheme = "cinema"
	updated, _, err := svc.UpdateInbound(existing)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Tag != tag || tag == "" || updated.Id != id || updated.Listen != "127.0.0.1" || len(cfg.Routes) != 1 || cfg.Domain != "example.com" {
		t.Fatalf("legacy inbound was not connected to the website: %+v", cfg)
	}
	updated.SiteAction = "detach"
	if countHostRows(t, "inbound_id = ?", id) != 1 {
		t.Fatal("duplicate host after attaching site")
	}
	restored, _, err := svc.UpdateInbound(updated)
	if countHostRows(t, "id = ?", manual.Id) != 1 {
		t.Fatal("manual host removed on detach")
	}
	if err != nil || restored.Tag != tag {
		t.Fatalf("lost routing tag on detach: %v", err)
	}
}

func TestXHTTPSiteLifecycle(t *testing.T) {
	svc, cfg, stream := siteFixture(t)
	input := func(port int, action string) *model.Inbound {
		return &model.Inbound{Enable: true, Protocol: model.VLESS, Listen: "0.0.0.0", Port: port, Settings: `{"clients":[],"decryption":"none"}`, StreamSettings: stream, SiteAction: action, SiteTheme: "cinema"}
	}
	first, _, err := svc.AddInbound(input(24551, "create"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 1 || first.Listen != "127.0.0.1" || cfg.Routes[0].Port != first.Port || cfg.Routes[0].Path != "/media/live/" || strings.Contains(first.StreamSettings, "tlsSettings") {
		t.Fatalf("unexpected effective config: %+v", cfg)
	}
	raw, err := json.Marshal(first)
	if err != nil || strings.Contains(string(raw), "OriginalStream") || strings.Contains(string(raw), "siteAction") {
		t.Fatalf("site state in API response: %v", err)
	}
	var host model.Host
	if err := database.GetDB().Where("inbound_id = ?", first.Id).First(&host).Error; err != nil || host.Security != "tls" || host.Port != 443 || host.Address != "example.com" || host.Sni != host.Address || host.Path != "/media/live/" || host.Fingerprint != "firefox" {
		t.Fatalf("host: %+v %v", host, err)
	}
	if err := (&HostService{}).DeleteHostGroup(host.GroupId); !errors.Is(err, errSiteFields) {
		t.Fatalf("deleted managed host: %v", err)
	}
	if _, _, err = svc.AddInbound(input(24552, "create")); !errors.Is(err, errSiteDomain) {
		t.Fatalf("second site: %v", err)
	}
	wrong := input(24553, "attach")
	wrong.StreamSettings = strings.ReplaceAll(stream, "example.com", "other.example")
	if _, _, err = svc.AddInbound(wrong); !errors.Is(err, errSiteDomain) {
		t.Fatalf("other domain: %v", err)
	}
	second, _, err := svc.AddInbound(input(24552, ""))
	if err != nil {
		t.Fatal(err)
	}
	second.SiteAction = "attach"
	second, _, err = svc.UpdateInbound(second)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 2 || cfg.Routes[0].Path == cfg.Routes[1].Path || first.Port == second.Port {
		t.Fatalf("colliding routes: %+v", cfg.Routes)
	}
	changed := *first
	changed.Port++
	if _, _, err = svc.UpdateInbound(&changed); !errors.Is(err, errSiteFields) {
		t.Fatalf("port changed: %v", err)
	}
	first.Remark = "edited"
	if _, _, err = svc.UpdateInbound(first); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id     int
		enable bool
		count  int
	}{{first.Id, false, 1}, {second.Id, false, 0}, {first.Id, true, 1}, {second.Id, true, 2}} {
		if _, err = svc.SetInboundEnable(tc.id, tc.enable); err != nil || len(cfg.Routes) != tc.count {
			t.Fatalf("toggle: %v, routes: %+v", err, cfg.Routes)
		}
	}
	cert := cfg.CertFile
	first.SiteAction = "detach"
	if _, _, err = svc.UpdateInbound(first); err != nil {
		t.Fatal(err)
	}
	restored, err := svc.GetInbound(first.Id)
	if err != nil || restored.SiteState != "" || restored.Port != 24551 || restored.Listen != "0.0.0.0" || restored.StreamSettings != stream || restored.Remark != "edited" {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	if len(cfg.Routes) != 1 || cfg.Routes[0].Port != second.Port {
		t.Fatal("removed a shared site")
	}
	if _, _, err = svc.DelInbounds([]int{second.Id}); err != nil || len(cfg.Routes) != 0 {
		t.Fatalf("bulk delete: %v, routes %v", err, cfg.Routes)
	}
	var count int64
	if err = database.GetDB().Model(&model.Host{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("hosts left: %d (%v)", count, err)
	}
	if _, err = os.Stat(cert); err != nil {
		t.Fatal(err)
	}
}

func TestXHTTPSiteHostFingerprintUpdate(t *testing.T) {
	svc, _, stream := siteFixture(t)
	inbound, _, err := svc.AddInbound(&model.Inbound{
		Enable: true, Protocol: model.VLESS, Port: 24573, Settings: `{"clients":[],"decryption":"none"}`,
		StreamSettings: stream, SiteAction: "create",
	})
	if err != nil {
		t.Fatal(err)
	}
	hosts := &HostService{}
	groups, err := hosts.GetHostsByInbound(inbound.Id)
	if err != nil || len(groups) != 1 {
		t.Fatalf("hosts: %+v, %v", groups, err)
	}
	group := groups[0]
	req := *group
	req.GroupId = ""
	req.Fingerprint = "  SaFaRi "
	req.Snis = []string{group.Sni}
	req.Tags = []string{}
	req.NodeGuids = []string{}
	rows, err := hosts.UpdateHostGroup(group.GroupId, &req)
	if err != nil || len(rows) != 1 || rows[0].Fingerprint != "safari" || rows[0].Path != group.Path {
		t.Fatalf("updated hosts: %+v, %v", rows, err)
	}
	changed := req
	changed.Fingerprint = "chrome"
	changed.Hosts = []string{"other.example.com:443"}
	if _, err = hosts.UpdateHostGroup(group.GroupId, &changed); !errors.Is(err, errSiteFields) {
		t.Fatalf("protected address update: %v", err)
	}
	changed = req
	changed.Fingerprint = "not-a-fingerprint"
	if _, err = hosts.UpdateHostGroup(group.GroupId, &changed); err == nil {
		t.Fatal("accepted an invalid TLS fingerprint")
	}
	saved, err := hosts.GetHostGroup(group.GroupId)
	if err != nil || saved.Fingerprint != "safari" || len(saved.Hosts) != 1 || saved.Hosts[0] != group.Hosts[0] {
		t.Fatalf("stored host: %+v, %v", saved, err)
	}
	req.Fingerprint = ""
	rows, err = hosts.UpdateHostGroup(group.GroupId, &req)
	if err != nil || len(rows) != 1 || rows[0].Fingerprint != "firefox" {
		t.Fatalf("reset hosts: %+v, %v", rows, err)
	}
}

func TestXHTTPSiteRollback(t *testing.T) {
	svc, cfg, stream := siteFixture(t)
	ib := &model.Inbound{Enable: true, Protocol: model.VLESS, Port: 24742, Settings: `{"clients":[],"decryption":"none"}`, StreamSettings: stream, SiteAction: "create"}
	failed := errors.New("save failed")
	_, _, err := svc.saveSiteChange(ib, true, func(*model.Inbound) (*model.Inbound, bool, error) {
		if len(cfg.Routes) != 1 {
			t.Fatal("site not started")
		}
		return nil, false, failed
	})
	if !errors.Is(err, failed) || len(cfg.Routes) != 0 {
		t.Fatalf("failed save: %v, config %+v", err, cfg)
	}
}
