package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/xhttpsite"
)

const (
	siteUnit = "ex3-xhttp-site.service"
	siteDir  = "/run/ex3-xhttp-site"
	siteFile = siteDir + "/config.json"
)

var applySiteConfig = syncSiteProcess

// ReconcileXHTTPSite also covers restarts, quota expiry and automatic traffic resets.
func ReconcileXHTTPSite() {
	if runtime.GOOS != "linux" {
		return
	}
	siteMu.Lock()
	defer siteMu.Unlock()
	if err := refreshSite(); err != nil {
		logger.Warning("XHTTP site: ", err)
	}
}

func refreshSite() error {
	info, err := XHTTPSiteStatus()
	if err != nil {
		return err
	}
	return applySiteConfig(info.config())
}

func siteCommand(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w (%s)", name, err, bytes.TrimSpace(out))
	}
	return nil
}

func siteListening() bool {
	return siteCommand("systemctl", "is-active", "--quiet", siteUnit) == nil
}

func stopSite() error {
	if _, err := os.Stat(siteDir); os.IsNotExist(err) {
		return nil
	}
	_, configErr := os.Stat(siteFile)
	_, readyErr := os.Stat(siteFile + ".ready")
	if os.IsNotExist(configErr) && os.IsNotExist(readyErr) {
		return os.Remove(siteDir)
	}
	// Removing the config also stops the child if the system manager is unavailable.
	if err := os.Remove(siteFile); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := siteCommand("systemctl", "stop", siteUnit); err != nil && siteListening() {
		return err
	}
	if err := os.Remove(siteFile + ".ready"); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(siteDir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func writeSiteConfig(raw []byte) error {
	tmp, err := os.CreateTemp(siteDir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), siteFile)
}

func syncSiteProcess(cfg xhttpsite.Config) error {
	if len(cfg.Routes) == 0 {
		return stopSite()
	}
	if runtime.GOOS != "linux" {
		return errors.New("Для сайта требуется Linux с systemd")
	}
	if err := os.MkdirAll(siteDir, 0o700); err != nil {
		return err
	}
	existing, err := os.ReadFile(siteFile)
	running := err == nil && siteListening()
	if running {
		var current xhttpsite.Config
		if json.Unmarshal(existing, &current) == nil {
			cfg.Revision = current.Revision
			want, _ := json.Marshal(cfg)
			ready, _ := os.ReadFile(siteFile + ".ready")
			if bytes.Equal(want, existing) && len(ready) > 0 && string(ready) == cfg.Revision {
				return nil
			}
		}
	} else {
		l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", ":443")
		if err != nil {
			return errSitePort
		}
		_ = l.Close()
	}
	cfg.Revision = siteRand()
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err = writeSiteConfig(raw); err != nil {
		return err
	}
	if !running {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err = siteCommand("systemd-run", "--quiet", "--collect", "--unit="+siteUnit,
			"--property=NoNewPrivileges=yes", "--property=ProtectSystem=strict",
			"--property=ReadWritePaths="+siteDir, "--property=PrivateTmp=yes",
			"--property=CapabilityBoundingSet=CAP_NET_BIND_SERVICE CAP_DAC_OVERRIDE",
			"--property=Restart=on-failure", "--property=RestartSec=3s", "--property=TimeoutStopSec=5s",
			"--setenv=GOMEMLIMIT=40MiB", exe, "xhttp-site", siteFile); err != nil {
			return err
		}
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		ready, err := os.ReadFile(siteFile + ".ready")
		if err == nil && string(ready) == cfg.Revision {
			return nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	return errors.New("Сайт не подтвердил запуск. Проверьте сертификат и журнал ex3-xhttp-site")
}
