package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/xhttpsite"
	"github.com/mhsanaei/3x-ui/v3/internal/xhttpsite/portal"

	"gorm.io/gorm"
)

const siteHostPrefix = model.XHTTPSiteHostPrefix

var (
	siteMu         sync.Mutex
	errSiteFields  = errors.New("Сначала отключите сайт-заглушку, чтобы изменить защищённые параметры подключения")
	errSitePort    = errors.New("Порт 443 занят")
	errSiteInvalid = errors.New("Нужно локальное подключение VLESS + XHTTP + TLS с доменным сертификатом")
	errSiteDomain  = errors.New("Сайт-заглушка уже создан. Подключить можно только тот же домен")
)

// The snapshot lives on the inbound so backups, deletes and ID reuse cannot orphan it.
type siteSnapshot struct {
	Domain, CertFile, KeyFile, Theme, Seed string
	OriginalListen, OriginalStream         string
	OriginalPort                           int
	Group, Path                            string
	Port                                   int
}

type siteMember struct {
	ID      int    `json:"id"`
	Enabled bool   `json:"enabled"`
	Path    string `json:"path"`
	state   siteSnapshot
}

type siteInfo struct {
	Domain   string       `json:"domain"`
	CertFile string       `json:"certFile,omitempty"`
	KeyFile  string       `json:"keyFile,omitempty"`
	Theme    string       `json:"theme"`
	Bindings []siteMember `json:"bindings"`
}

// XHTTPSiteStatus returns only the public metadata needed by the inbound editor.
func XHTTPSiteStatus() (siteInfo, error) {
	return xhttpSiteStatus(database.GetDB())
}

func xhttpSiteStatus(db *gorm.DB) (siteInfo, error) {
	out := siteInfo{Bindings: []siteMember{}}
	var rows []model.Inbound
	if err := db.Select("id", "enable", "site_state").Where("site_state <> '' AND node_id IS NULL").Order("id").Find(&rows).Error; err != nil {
		return out, err
	}
	for _, row := range rows {
		var st siteSnapshot
		if err := json.Unmarshal([]byte(row.SiteState), &st); err != nil {
			return out, err
		}
		out.Domain, out.Theme = st.Domain, st.Theme
		out.CertFile, out.KeyFile = st.CertFile, st.KeyFile
		out.Bindings = append(out.Bindings, siteMember{row.Id, row.Enable, st.Path, st})
	}
	return out, nil
}

func (info siteInfo) config() xhttpsite.Config {
	var cfg xhttpsite.Config
	for _, m := range info.Bindings {
		st := m.state
		cfg.Domain, cfg.CertFile, cfg.KeyFile, cfg.Theme, cfg.Seed = st.Domain, st.CertFile, st.KeyFile, st.Theme, st.Seed
		if m.Enabled {
			cfg.Routes = append(cfg.Routes, xhttpsite.Route{Path: st.Path, Port: st.Port})
		}
	}
	return cfg
}

func siteRand() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func siteLoopbackPort(ib *model.Inbound) (int, error) {
	candidate := *ib
	candidate.Listen = "127.0.0.1"
	for i := 0; i < 16; i++ {
		address := "127.0.0.1:0"
		if i == 0 {
			address = "127.0.0.1:10443"
		}
		listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp4", address)
		if err != nil {
			if i == 0 {
				continue
			}
			return 0, err
		}
		candidate.Port = listener.Addr().(*net.TCPAddr).Port
		_ = listener.Close()
		if candidate.Port == ib.Port {
			continue
		}
		conflict, err := checkPortConflictTx(database.GetDB(), &candidate, ib.Id)
		if err != nil {
			return 0, err
		}
		if conflict == nil {
			return candidate.Port, nil
		}
	}
	return 0, errors.New("Нет свободного локального порта")
}

func siteStream(ib *model.Inbound) (map[string]any, map[string]any, error) {
	var stream map[string]any
	if ib.Protocol != model.VLESS || ib.NodeID != nil || json.Unmarshal([]byte(ib.StreamSettings), &stream) != nil || stream["network"] != "xhttp" {
		return nil, nil, errSiteInvalid
	}
	x, ok := stream["xhttpSettings"].(map[string]any)
	if !ok || x == nil {
		return nil, nil, errSiteInvalid
	}
	return stream, x, nil
}

func siteFieldsUnchanged(ib *model.Inbound, stored string) error {
	if stored == "" {
		return nil
	}
	var st siteSnapshot
	stream, x, err := siteStream(ib)
	if err != nil || json.Unmarshal([]byte(stored), &st) != nil || ib.Listen != "127.0.0.1" || ib.Port != st.Port ||
		stream["security"] != "none" || x["path"] != st.Path || x["host"] != st.Domain || x["acceptProxyProtocol"] == true {
		return errSiteFields
	}
	return nil
}

func sitePath(raw string, members []siteMember) string {
	raw, _, _ = strings.Cut(raw, "?")
	path := "/" + strings.Trim(raw, "/") + "/"
	if path == "//" {
		path = "/media/live/"
	}
	for _, m := range members {
		if strings.HasPrefix(path, m.Path) || strings.HasPrefix(m.Path, path) {
			return "/media/" + siteRand()[:12] + "/"
		}
	}
	return path
}

func (info *siteInfo) connect(ib *model.Inbound, action, theme, root string) error {
	stream, x, err := siteStream(ib)
	// Older installations terminated TLS at an external reverse proxy.
	legacy := ib.Id > 0 && (ib.Listen == "127.0.0.1" || ib.Listen == "::1" || ib.Listen == "localhost") &&
		(stream["security"] == "none" || stream["security"] == nil || stream["security"] == "")
	if err != nil || (!legacy && (stream["security"] != "tls" || x["acceptProxyProtocol"] == true)) {
		return errSiteInvalid
	}
	tls, _ := stream["tlsSettings"].(map[string]any)
	domain, _ := tls["serverName"].(string)
	if legacy || strings.TrimSpace(domain) == "" {
		domain, _ = x["host"].(string)
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if ValidateDomainName(domain) != nil {
		return errSiteInvalid
	}
	st := siteSnapshot{Domain: domain, Group: siteHostPrefix + siteRand(), OriginalListen: ib.Listen, OriginalPort: ib.Port, OriginalStream: ib.StreamSettings}
	switch action {
	case "create":
		if len(info.Bindings) != 0 {
			return errSiteDomain
		}
		public := *ib
		public.Listen, public.Port = "", 443
		conflict, err := checkPortConflictTx(database.GetDB(), &public, ib.Id)
		if err != nil {
			return err
		}
		if conflict != nil {
			return errSitePort
		}
		certs, _ := tls["certificates"].([]any)
		if legacy {
			certs = nil
		}
		for _, entry := range certs {
			cert, _ := entry.(map[string]any)
			if cert["usage"] == "verify" {
				continue
			}
			st.CertFile, _ = cert["certificateFile"].(string)
			st.KeyFile, _ = cert["keyFile"].(string)
			if st.CertFile != "" && st.KeyFile != "" {
				break
			}
		}
		if st.CertFile == "" || st.KeyFile == "" {
			st.CertFile = filepath.Join(root, domain, "fullchain.pem")
			st.KeyFile = filepath.Join(root, domain, "privkey.pem")
			if !validDomainCertPair(st.CertFile, st.KeyFile, domain, time.Now()) {
				return fmt.Errorf("Не найден действующий сертификат для %s в %s. Укажите сертификат и ключ во вкладке «Безопасность» → TLS", domain, filepath.Dir(st.CertFile))
			}
		}
		st.Seed = siteRand()
		if theme == "" || theme == "random" {
			themes := []string{"cinema", "travel", "music", "nature", "tech", "sport", "culture"}
			idx, _ := strconv.ParseUint(st.Seed[:8], 16, 32)
			theme = themes[int(idx%uint64(len(themes)))]
		}
		if !portal.ValidTheme(theme) {
			return errors.New("Неизвестная тема сайта")
		}
		st.Theme = theme
	case "attach":
		if len(info.Bindings) == 0 || info.Domain != domain {
			return errSiteDomain
		}
		first := info.Bindings[0].state
		st.CertFile, st.KeyFile, st.Seed, st.Theme = first.CertFile, first.KeyFile, first.Seed, first.Theme
	default:
		return errSiteInvalid
	}
	path, _ := x["path"].(string)
	st.Path = sitePath(path, info.Bindings)
	st.Port, err = siteLoopbackPort(ib)
	if err != nil {
		return err
	}
	stream["security"] = "none"
	if legacy {
		// The built-in HTTP proxy sends no PROXY preamble. Detach restores both flags.
		delete(x, "acceptProxyProtocol")
		sockopt, _ := stream["sockopt"].(map[string]any)
		delete(sockopt, "acceptProxyProtocol")
	}
	delete(stream, "tlsSettings")
	x["host"], x["path"] = st.Domain, st.Path
	raw, err := json.Marshal(stream)
	if err != nil {
		return err
	}
	saved, err := json.Marshal(st)
	if err != nil {
		return err
	}
	ib.Listen, ib.Port, ib.StreamSettings, ib.SiteState = "127.0.0.1", st.Port, string(raw), string(saved)
	info.Bindings = append(info.Bindings, siteMember{ib.Id, ib.Enable, st.Path, st})
	return nil
}

func (info *siteInfo) change(ib *model.Inbound, action, theme string) error {
	idx := slices.IndexFunc(info.Bindings, func(m siteMember) bool { return m.ID == ib.Id })
	if action != "detach" {
		if idx >= 0 {
			return errSiteFields
		}
		return info.connect(ib, action, theme, certRoot)
	}
	if idx < 0 {
		return errors.New("Подключение не привязано к сайту")
	}
	st := info.Bindings[idx].state
	if st.OriginalPort == 443 && len(info.Bindings) > 1 {
		return errSitePort
	}
	ib.Listen, ib.Port, ib.StreamSettings, ib.SiteState = st.OriginalListen, st.OriginalPort, st.OriginalStream, ""
	info.Bindings = slices.Delete(info.Bindings, idx, idx+1)
	return nil
}

type siteSave func(*model.Inbound) (*model.Inbound, bool, error)

// Start or reload before committing. A failed validation or DB write restores the previous process.
func (s *InboundService) saveSiteChange(ib *model.Inbound, adding bool, save siteSave) (*model.Inbound, bool, error) {
	ib.SiteState = ""
	if adding {
		ib.Id = 0
	}
	if ib.SiteAction == "" {
		return save(ib)
	}
	if s.FromNodeSync {
		return ib, false, errSiteInvalid
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	if !adding {
		old, err := s.GetInbound(ib.Id)
		if err != nil {
			return ib, false, err
		}
		if old.NodeID != nil || old.Protocol != model.VLESS {
			return ib, false, errSiteInvalid
		}
		ib.Enable = old.Enable
	}
	info, err := XHTTPSiteStatus()
	if err != nil {
		return ib, false, err
	}
	before := info.config()
	if err = info.change(ib, ib.SiteAction, ib.SiteTheme); err != nil {
		return ib, false, err
	}
	after := info.config()
	if ib.SiteAction != "detach" {
		if err = xhttpsite.Validate(after); err != nil {
			return ib, false, err
		}
	}
	if err = applySiteConfig(after); err == nil {
		var result *model.Inbound
		var restart bool
		result, restart, err = save(ib)
		if err == nil {
			result.SiteAction, result.SiteTheme = "", ""
			return result, restart, nil
		}
	}
	if rollbackErr := applySiteConfig(before); rollbackErr != nil {
		logger.Warning("XHTTP site rollback: ", rollbackErr)
	}
	return ib, false, err
}

func writeSiteHost(tx *gorm.DB, ib *model.Inbound, oldState string) error {
	if ib.SiteAction == "" {
		return nil
	}
	var st siteSnapshot
	if ib.SiteAction == "detach" {
		if err := json.Unmarshal([]byte(oldState), &st); err != nil {
			return err
		}
		if _, err := database.DeleteHosts(tx, "inbound_id = ? AND group_id = ?", ib.Id, st.Group); err != nil {
			return err
		}
		return database.PruneHostGroupClientGroupsTx(tx)
	}
	if err := json.Unmarshal([]byte(ib.SiteState), &st); err != nil {
		return err
	}
	host := &model.Host{
		InboundId:   ib.Id,
		GroupId:     st.Group,
		Remark:      fmt.Sprintf("XHTTP · %s", st.Domain),
		Address:     st.Domain,
		Port:        443,
		Security:    "tls",
		Sni:         st.Domain,
		HostHeader:  st.Domain,
		Path:        st.Path,
		Alpn:        []string{"h2", "http/1.1"},
		Fingerprint: model.XHTTPSiteDefaultFingerprint,
	}
	if matched, err := siteHostExists(tx, host); matched || err != nil {
		return err
	}
	return tx.Create(host).Error
}

// A hand-configured TLS endpoint from an older reverse proxy belongs to
// its owner. Reuse an equivalent active row without taking it over on detach.
func siteHostExists(tx *gorm.DB, host *model.Host) (bool, error) {
	var count int64
	err := tx.Model(&model.Host{}).
		Where("inbound_id = ? AND address = ? AND port = ? AND security = ? AND is_disabled = ? AND is_hidden = ?", host.InboundId, host.Address, host.Port, host.Security, false, false).
		Where("sni IN ? AND host_header IN ? AND path IN ?", []string{"", host.Sni}, []string{"", host.HostHeader}, []string{"", host.Path}).
		Count(&count).Error
	return count != 0, err
}
