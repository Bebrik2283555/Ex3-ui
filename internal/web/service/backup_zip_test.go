package service

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestFullBackupCarriesXHTTPSiteAndManagedTLSFiles(t *testing.T) {
	setupBulkDB(t)
	root := t.TempDir()
	certFile := filepath.Join(root, "fullchain.pem")
	keyFile := filepath.Join(root, "privkey.pem")
	externalKey := filepath.Join(t.TempDir(), "external.key")
	for path, content := range map[string]string{certFile: "certificate", keyFile: "private key", externalKey: "external secret"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st := siteSnapshot{
		Domain: "example.com", Theme: "cinema", CertFile: certFile, KeyFile: keyFile,
		Seed: "private-seed", OriginalStream: "private-original-stream", Port: 10443, OriginalPort: 8443, Path: "/media/live/",
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	ib := model.Inbound{Enable: true, Protocol: model.VLESS, Tag: "site-backup", SiteState: string(raw)}
	db := database.GetDB()
	if err := db.Create(&ib).Error; err != nil {
		t.Fatal(err)
	}
	host := model.Host{InboundId: ib.Id, Address: st.Domain, Port: 443, Path: st.Path}
	if err := db.Create(&host).Error; err != nil {
		t.Fatal(err)
	}

	checkBackup := func(wantKey string, wantExternal bool) *zip.Reader {
		t.Helper()
		rawZip, _, err := (&ServerService{}).fullBackup("localhost", root)
		if err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
		if err != nil {
			t.Fatal(err)
		}
		manifestRaw, err := readZipEntry(zr, "manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		var got fullBackupManifest
		if err := json.Unmarshal(manifestRaw, &got); err != nil {
			t.Fatal(err)
		}
		site := got.XHTTPSite
		wantBinding := fullBackupSiteBinding{ID: ib.Id, Path: st.Path, Enabled: true, Port: st.Port, OriginalPort: st.OriginalPort}
		if site == nil || site.Domain != st.Domain || site.Theme != st.Theme || site.CertFile != st.CertFile ||
			site.KeyFile != wantKey || site.PublicPort != host.Port || !slices.Equal(site.Bindings, []fullBackupSiteBinding{wantBinding}) {
			t.Fatalf("unexpected site manifest: %+v", site)
		}
		if wantExternal != slices.Contains(site.ExternalTLSFiles, wantKey) {
			t.Fatalf("external TLS paths = %q", site.ExternalTLSFiles)
		}
		if bytes.Contains(manifestRaw, []byte(st.Seed)) || bytes.Contains(manifestRaw, []byte(st.OriginalStream)) ||
			bytes.Contains(manifestRaw, []byte("private key")) {
			t.Fatal("site secrets leaked into the manifest")
		}
		return zr
	}

	zr := checkBackup(keyFile, false)
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (&ServerService{}).fullBackup("localhost", root); err == nil || !strings.Contains(err.Error(), "privkey.pem") {
		t.Fatalf("missing managed TLS key: %v", err)
	}
	externalSnapshot := st
	externalSnapshot.KeyFile = externalKey
	externalState, err := json.Marshal(externalSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&ib).Update("site_state", string(externalState)).Error; err != nil {
		t.Fatal(err)
	}
	externalZip := checkBackup(externalKey, true)
	externalManifest, err := readZipEntry(externalZip, "manifest.json")
	if err != nil || bytes.Contains(externalManifest, []byte("external secret")) {
		t.Fatalf("external private key material in manifest: %v", err)
	}
	for _, f := range externalZip.File {
		if strings.HasPrefix(f.Name, "cert/") && f.Name != "cert/fullchain.pem" {
			t.Fatalf("unexpected archived certificate %q", f.Name)
		}
	}
	restoreRoot := filepath.Join(t.TempDir(), "cert")
	var restoredDB bytes.Buffer
	if err := unpackFullBackup(zr, restoreRoot, &restoredDB); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"fullchain.pem": "certificate", "privkey.pem": "private key"} {
		got, err := os.ReadFile(filepath.Join(restoreRoot, name))
		if err != nil || string(got) != want {
			t.Fatalf("restored %s = %q, %v", name, got, err)
		}
	}
	restoredPath := filepath.Join(t.TempDir(), "restored.db")
	if err := os.WriteFile(restoredPath, restoredDB.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := database.CloseDB(); err != nil {
		t.Fatal(err)
	}
	if err := database.InitDB(restoredPath); err != nil {
		t.Fatal(err)
	}
	db = database.GetDB()
	var restored model.Inbound
	if err := db.First(&restored, ib.Id).Error; err != nil || restored.SiteState != string(raw) {
		t.Fatalf("restored site state changed: %v", err)
	}
	var restoredHost model.Host
	if err := db.First(&restoredHost, host.Id).Error; err != nil || restoredHost.Address != host.Address ||
		restoredHost.Port != host.Port || restoredHost.Path != host.Path {
		t.Fatalf("restored site host = %+v, %v", restoredHost, err)
	}
}

func TestRestoreCertsRejectsSymlinkLeavingManagedRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "example.com")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	const rel = "example.com/privkey.pem"
	outsideFile := filepath.Join(outside, "privkey.pem")
	if err := os.WriteFile(outsideFile, []byte("existing key"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := addZipFile(zw, "cert/"+rel, []byte("archive key")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if err := restoreCertsAt(zr, []string{rel}, root); err == nil || !strings.Contains(err.Error(), "restore certificate") {
		t.Fatalf("symlinked destination was accepted: %v", err)
	}
	got, err := os.ReadFile(outsideFile)
	if err != nil || string(got) != "existing key" {
		t.Fatalf("outside file was changed: %q, %v", got, err)
	}
}

func readZipEntry(zr *zip.Reader, name string) ([]byte, error) {
	f, err := zr.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// A full backup is all-or-error: every readable certificate file must land in
// the archive and be listed in the manifest.
func TestAppendCertDirAtIncludesCerts(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "example.com"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "example.com", "fullchain.pem"), []byte("cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "account.key"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var manifest fullBackupManifest
	if err := appendCertDirAt(zw, &manifest, root); err != nil {
		t.Fatalf("appendCertDirAt: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	for _, want := range []string{"cert/example.com/fullchain.pem", "cert/account.key"} {
		if !slices.Contains(names, want) {
			t.Fatalf("archive names = %v, want %s", names, want)
		}
	}
	if !slices.Contains(manifest.Certs, "example.com/fullchain.pem") ||
		!slices.Contains(manifest.Certs, "account.key") {
		t.Fatalf("manifest certs = %v", manifest.Certs)
	}
}

// Skipping an oversized certificate would produce a valid but incomplete
// archive, so the backup must fail instead.
func TestAppendCertDirAtRejectsOversizedCert(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "huge.pem")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxCertFileBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var manifest fullBackupManifest
	err = appendCertDirAt(zw, &manifest, root)
	_ = zw.Close()
	if err == nil || !strings.Contains(err.Error(), "certificate limit") {
		t.Fatalf("appendCertDirAt error = %v, want the certificate size limit", err)
	}
}
