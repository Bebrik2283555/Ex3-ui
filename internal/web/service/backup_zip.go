package service

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/config"
)

// certRoot is where ACME and panel certificates live on a Linux host. XHTTP and
// TLS inbounds reference files below it, so a database-only backup restores a
// panel that cannot serve those inbounds. The full backup carries them along.
const certRoot = "/root/cert"

const (
	fullBackupVersion  = 1
	maxCertBackupBytes = 64 << 20
	maxCertFileBytes   = 10 << 20
)

type fullBackupManifest struct {
	Version   int             `json:"version"`
	Created   string          `json:"created"`
	DBFile    string          `json:"dbFile"`
	Certs     []string        `json:"certs"`
	XHTTPSite *fullBackupSite `json:"xhttpSite,omitempty"`
}

type fullBackupSite struct {
	Domain           string                  `json:"domain"`
	Theme            string                  `json:"theme"`
	PublicPort       int                     `json:"publicPort"`
	CertFile         string                  `json:"certFile"`
	KeyFile          string                  `json:"keyFile"`
	ExternalTLSFiles []string                `json:"externalTlsFiles,omitempty"`
	Bindings         []fullBackupSiteBinding `json:"bindings"`
}

type fullBackupSiteBinding struct {
	ID           int    `json:"id"`
	Path         string `json:"path"`
	Enabled      bool   `json:"enabled"`
	Port         int    `json:"loopbackPort"`
	OriginalPort int    `json:"originalPort"`
}

// FullBackup packages the database and managed certificates with a manifest.
func (s *ServerService) FullBackup(requestHost string) ([]byte, string, error) {
	return s.fullBackup(requestHost, backupCertRoot())
}

func backupCertRoot() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	return certRoot
}

func (s *ServerService) backupDBWithSite() ([]byte, siteInfo, error) {
	siteMu.Lock()
	defer siteMu.Unlock()
	info, err := XHTTPSiteStatus()
	if err != nil {
		return nil, info, err
	}
	db, err := s.GetDb()
	return db, info, err
}

func (s *ServerService) fullBackup(requestHost, root string) ([]byte, string, error) {
	db, site, err := s.backupDBWithSite()
	if err != nil {
		return nil, "", err
	}
	filename := s.BackupFilename(requestHost)
	dbName := "backup.db"
	if strings.HasSuffix(filename, ".dump") {
		dbName = "backup.dump"
	}
	manifest := fullBackupManifest{
		Version: fullBackupVersion,
		Created: time.Now().Format(time.RFC3339),
		DBFile:  "db/" + dbName,
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	defer func() { _ = zw.Close() }()
	if err := addZipFile(zw, manifest.DBFile, db); err != nil {
		return nil, "", err
	}

	if root != "" {
		if err := appendCertDirAt(zw, &manifest, root); err != nil {
			return nil, "", err
		}
	}
	if err := manifest.addXHTTPSite(site, root); err != nil {
		return nil, "", err
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, "", err
	}
	if err := addZipFile(zw, "manifest.json", manifestBytes); err != nil {
		return nil, "", err
	}
	if err := zw.Close(); err != nil {
		return nil, "", err
	}

	name := strings.TrimSuffix(filename, filepath.Ext(filename)) + ".zip"
	return buf.Bytes(), name, nil
}

func (m *fullBackupManifest) addXHTTPSite(info siteInfo, root string) error {
	if len(info.Bindings) == 0 {
		return nil
	}
	site := &fullBackupSite{
		Domain: info.Domain, Theme: info.Theme, PublicPort: 443,
		CertFile: info.CertFile, KeyFile: info.KeyFile,
		Bindings: make([]fullBackupSiteBinding, 0, len(info.Bindings)),
	}
	for _, binding := range info.Bindings {
		site.Bindings = append(site.Bindings, fullBackupSiteBinding{
			ID: binding.ID, Path: binding.Path, Enabled: binding.Enabled,
			Port: binding.state.Port, OriginalPort: binding.state.OriginalPort,
		})
	}
	for _, name := range []string{site.CertFile, site.KeyFile} {
		rel, err := filepath.Rel(root, name)
		if root == "" || !filepath.IsAbs(name) || err != nil || !filepath.IsLocal(rel) {
			site.ExternalTLSFiles = append(site.ExternalTLSFiles, name)
			continue
		}
		if filepath.Clean(name) != name || !slices.Contains(m.Certs, filepath.ToSlash(rel)) {
			return fmt.Errorf("full backup: managed XHTTP site TLS file %q was not archived", name)
		}
	}
	m.XHTTPSite = site
	return nil
}

func addZipFile(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func appendCertDirAt(zw *zip.Writer, manifest *fullBackupManifest, root string) error {
	certs, err := openBackupCertRoot(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("full backup: inspect %s: %w", root, err)
	}
	defer certs.Close()
	var total int64
	return fs.WalkDir(certs.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("full backup: walk %s: %w", name, walkErr)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		fi, err := entry.Info()
		if err != nil {
			return err
		}
		if fi.Size() > maxCertFileBytes {
			return fmt.Errorf("full backup: %s is %d bytes, above the %d-byte certificate limit",
				name, fi.Size(), maxCertFileBytes)
		}
		f, err := certs.Open(filepath.FromSlash(name))
		if err != nil {
			return fmt.Errorf("full backup: read %s: %w", name, err)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxCertFileBytes+1))
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("full backup: read %s: %w", name, err)
		}
		if len(data) > maxCertFileBytes {
			return fmt.Errorf("full backup: %s is above the %d-byte certificate limit", name, maxCertFileBytes)
		}
		total += int64(len(data))
		if total > maxCertBackupBytes {
			return fmt.Errorf("full backup: certificates exceed the %d-byte archive limit at %s",
				maxCertBackupBytes, name)
		}
		if err := addZipFile(zw, "cert/"+name, data); err != nil {
			return err
		}
		manifest.Certs = append(manifest.Certs, name)
		return nil
	})
}

// ImportBackup accepts either a plain DB/dump upload or the ZIP produced by
// FullBackup. Certificates are restored before the database so inbound paths
// already point at files that exist.
func (s *ServerService) ImportBackup(file multipart.File, keepHostSettings bool) error {
	return s.ImportBackupContext(context.Background(), file, keepHostSettings)
}

func (s *ServerService) ImportBackupContext(ctx context.Context, file multipart.File, keepHostSettings bool) error {
	head := make([]byte, 4)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if n < 4 || !bytes.Equal(head, []byte("PK\x03\x04")) {
		return s.ImportDBContext(ctx, file, keepHostSettings)
	}

	raw, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return fmt.Errorf("invalid backup archive: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(config.GetDBPath()), ".restore-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	defer tmp.Close()

	if err := unpackFullBackup(zr, backupCertRoot(), tmp); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return s.ImportDBContext(ctx, tmp, keepHostSettings)
}

func unpackFullBackup(zr *zip.Reader, root string, db io.Writer) error {
	var manifest struct {
		Certs []string `json:"certs"`
	}
	var dbFile *zip.File
	for _, f := range zr.File {
		if f.Name == "manifest.json" {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			err = json.NewDecoder(rc).Decode(&manifest)
			_ = rc.Close()
			if err != nil {
				return fmt.Errorf("invalid backup manifest: %w", err)
			}
		}
		if dbFile == nil && strings.HasPrefix(f.Name, "db/") && f.Mode().IsRegular() {
			dbFile = f
		}
	}
	if dbFile == nil {
		return fmt.Errorf("backup archive has no database")
	}
	rc, err := dbFile.Open()
	if err != nil {
		return err
	}
	_, err = io.Copy(db, rc)
	_ = rc.Close()
	if err != nil {
		return err
	}
	// The database owns site state. Manifest metadata never supplies filesystem targets.
	if root != "" && len(manifest.Certs) > 0 {
		return restoreCertsAt(zr, manifest.Certs, root)
	}
	return nil
}

func restoreCertsAt(zr *zip.Reader, wanted []string, root string) error {
	entries := make(map[string]*zip.File, len(wanted))
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "cert/") {
			entries[f.Name] = f
		}
	}
	certs := make(map[string][]byte, len(wanted))
	var total int64
	for _, rel := range wanted {
		if rel == "." || !fs.ValidPath(rel) || strings.ContainsAny(rel, `\:`) || !filepath.IsLocal(filepath.FromSlash(rel)) {
			return fmt.Errorf("backup archive: invalid certificate path %q", rel)
		}
		f := entries["cert/"+rel]
		if f == nil {
			return fmt.Errorf("backup archive is missing certificate %s", rel)
		}
		if !f.Mode().IsRegular() {
			return fmt.Errorf("backup archive: certificate %q is not a regular file", rel)
		}
		if f.UncompressedSize64 > maxCertFileBytes {
			return fmt.Errorf("backup archive: certificate %s is %d bytes, above the %d-byte limit",
				rel, f.UncompressedSize64, maxCertFileBytes)
		}
		if total+int64(f.UncompressedSize64) > maxCertBackupBytes {
			return fmt.Errorf("backup archive: certificates exceed the %d-byte limit at %s",
				maxCertBackupBytes, rel)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxCertFileBytes+1))
		_ = rc.Close()
		if err != nil {
			return err
		}
		if len(data) > maxCertFileBytes || uint64(len(data)) != f.UncompressedSize64 {
			return fmt.Errorf("backup archive: invalid certificate size for %q", rel)
		}
		total += int64(len(data))
		certs[rel] = data
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	dir, err := openBackupCertRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	for rel, data := range certs {
		if err := writeRestoredCert(dir, filepath.FromSlash(rel), data); err != nil {
			return fmt.Errorf("restore certificate %q: %w", rel, err)
		}
	}
	return nil
}

func openBackupCertRoot(path string) (*os.Root, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a certificate directory", path)
	}
	return os.OpenRoot(path)
}

func writeRestoredCert(root *os.Root, name string, data []byte) error {
	dir := filepath.Dir(name)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".restore-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, name)
}
