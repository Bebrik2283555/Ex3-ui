package service

import (
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/amneziawg"
	"github.com/mhsanaei/3x-ui/v3/internal/amneziawgnet"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/sidecar"
	"github.com/mhsanaei/3x-ui/v3/internal/tuic"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"

	"gorm.io/gorm"
)

type transportBits uint8

const (
	transportTCP transportBits = 1 << iota
	transportUDP
)

func inboundTransports(protocol model.Protocol, streamSettings, settings string) transportBits {
	// protocols that ignore streamSettings entirely.
	switch protocol {
	case model.Hysteria, model.WireGuard, model.AmneziaWG, model.TUIC:
		return transportUDP
	case model.QWDTT, model.CSQTT:
		return transportUDP
	case model.OLCRTC:
		// olcRTC connects out to a WebRTC room and never opens a local
		// listener, so it cannot conflict with any port.
		return 0
	case model.MTProto:
		return transportTCP
	case model.MASQUE:
		return masqueTransports(streamSettings)
	}

	var bits transportBits

	// peek at streamSettings.network to spot udp-based transports.
	// parse errors are non-fatal: missing or weird streamSettings just
	// keeps the default tcp bit below.
	network := ""
	if streamSettings != "" {
		var ss map[string]any
		if json.Unmarshal([]byte(streamSettings), &ss) == nil {
			if n, _ := ss["network"].(string); n != "" {
				network = n
			}
		}
	}
	switch network {
	case "kcp", "quic":
		bits |= transportUDP
	default:
		bits |= transportTCP
	}

	// a few protocols carry their L4 choice in settings instead of (or in
	// addition to) streamSettings: SS / Tunnel via a CSV field that wins
	// outright, Mixed via an additive udp boolean.
	switch protocol {
	case model.Shadowsocks, model.Tunnel:
		key := "network"
		if protocol == model.Tunnel {
			key = "allowedNetwork"
		}
		if n, ok := settingsField(settings, key).(string); ok && n != "" {
			bits = 0
			for part := range strings.SplitSeq(n, ",") {
				switch strings.TrimSpace(part) {
				case "tcp":
					bits |= transportTCP
				case "udp":
					bits |= transportUDP
				}
			}
		}
	case model.Mixed:
		// socks/http "mixed" inbound: settings.udp=true means it
		// also relays udp on the same port (socks5 udp associate).
		if udpOn, _ := settingsField(settings, "udp").(bool); udpOn {
			bits |= transportUDP
		}
	}

	// safety net: never return zero, even if every parse failed.
	if bits == 0 {
		bits = transportTCP
	}
	return bits
}

// masqueTransports mirrors xray-core's MASQUE listener: HTTP/2 on TCP when the TLS
// ALPN offers h2, HTTP/3 on UDP when it offers h3 or does not offer h2.
func masqueTransports(streamSettings string) transportBits {
	var stream struct {
		TLSSettings struct {
			ALPN []string `json:"alpn"`
		} `json:"tlsSettings"`
	}
	_ = json.Unmarshal([]byte(streamSettings), &stream)
	h2 := slices.Contains(stream.TLSSettings.ALPN, "h2")
	var bits transportBits
	if h2 {
		bits |= transportTCP
	}
	if !h2 || slices.Contains(stream.TLSSettings.ALPN, "h3") {
		bits |= transportUDP
	}
	return bits
}

// bindAddr is a listen address plus sockopt.v6only. xray listens on "tcp"/"udp",
// so Go opens every wildcard, 0.0.0.0 included, dual-stack unless v6only is set.
type bindAddr struct {
	listen string
	v6only bool
}

var loopbackBind = bindAddr{listen: "127.0.0.1"}

func inboundBindAddr(ib *model.Inbound) bindAddr {
	return bindAddr{listen: ib.Listen, v6only: streamV6Only(ib.StreamSettings)}
}

func amneziawgKernelMode(ib *model.Inbound) bool {
	if ib == nil || ib.Protocol != model.AmneziaWG {
		return false
	}
	return amneziawgKernelModeSettings(ib.Settings)
}

func amneziawgKernelModeSettings(raw string) bool {
	var settings amneziawg.InboundSettings
	if err := json.Unmarshal([]byte(raw), &settings); err != nil || settings.Server == nil {
		return false
	}
	return settings.Server.KernelMode
}

// streamV6Only folds case as the core's JSON decoding does: the inbound form saves
// the key as "V6Only".
func streamV6Only(streamSettings string) bool {
	if !containsFoldASCII(streamSettings, "v6only") {
		return false
	}
	var stream struct {
		Sockopt struct {
			V6Only bool `json:"v6only"`
		} `json:"sockopt"`
	}
	_ = json.Unmarshal([]byte(streamSettings), &stream)
	return stream.Sockopt.V6Only
}

func listenOverlaps(a, b bindAddr) bool {
	if a.listen == b.listen {
		return true
	}
	familiesA, wildcardA, okA := bindFamilies(a)
	familiesB, wildcardB, okB := bindFamilies(b)
	if !okA || !okB {
		return wildcardA || wildcardB
	}
	return (wildcardA || wildcardB) && familiesA&familiesB != 0
}

type addrFamily uint8

const (
	familyIPv4 addrFamily = 1 << iota
	familyIPv6
)

// bindFamilies reports the address families a listen claims; ok is false for a
// listen that is not an IP, such as a unix socket path.
func bindFamilies(a bindAddr) (families addrFamily, wildcard, ok bool) {
	if isAnyListen(a.listen) {
		if a.v6only {
			return familyIPv6, true, true
		}
		return familyIPv4 | familyIPv6, true, true
	}
	ip := net.ParseIP(a.listen)
	if ip == nil {
		return 0, false, false
	}
	if ip.To4() != nil {
		return familyIPv4, false, true
	}
	return familyIPv6, false, true
}

func isAnyListen(s string) bool {
	return s == "" || s == "0.0.0.0" || s == "::" || s == "::0"
}

type portConflictDetail struct {
	InboundID int
	Remark    string
	Tag       string
	Listen    string
	Port      int
	// Role names the auxiliary listener (for example wgPort or routeXrayPort)
	// when the conflict is not with an inbound's main port.
	Role string
	// CandidateRole names the listener being saved when it collides with an
	// existing inbound's main port.
	CandidateRole string
	// Relay marks Port as an automatic loopback relay port, not a configured one.
	Relay bool
	// ForwardedBy is the peer whose port forward holds Port, when that is the
	// reason for the conflict.
	ForwardedBy string
	// PanelListener names the panel's own socket holding Port, when no inbound does.
	PanelListener string
	Transports    transportBits
}

// inboundLabel is how a conflict message names an inbound: remark, else tag, with its id.
func inboundLabel(remark, tag string, id int) string {
	name := remark
	if name == "" {
		name = tag
	}
	switch {
	case name == "":
		return fmt.Sprintf("#%d", id)
	case id > 0:
		return fmt.Sprintf("'%s' (#%d)", name, id)
	}
	// reserved/system inbounds (e.g. the Xray API) have no DB id.
	return fmt.Sprintf("'%s'", name)
}

func listenLabel(listen string) string {
	if isAnyListen(listen) {
		return "*"
	}
	return listen
}

// String renders the detail as a single-line, user-facing summary.
func (d *portConflictDetail) String() string {
	name := inboundLabel(d.Remark, d.Tag, d.InboundID)
	listen := listenLabel(d.Listen)
	port := fmt.Sprintf("port %d", d.Port)
	if d.Role != "" {
		port = fmt.Sprintf("%s %d", d.Role, d.Port)
	}
	if d.Relay {
		port = fmt.Sprintf("relay port %d", d.Port)
	}
	if d.PanelListener != "" {
		return fmt.Sprintf("%s (%s) already used by this panel's own %s on %s",
			port, transportTagSuffix(d.Transports), d.PanelListener, listen)
	}
	if d.ForwardedBy != "" {
		return fmt.Sprintf("%s (%s) already forwarded on inbound %s on %s by its client %s",
			port, transportTagSuffix(d.Transports), name, listen, d.ForwardedBy)
	}
	if d.CandidateRole != "" && d.Role == "" {
		return fmt.Sprintf("%s %d (%s) conflicts with inbound %s on %s",
			d.CandidateRole, d.Port, transportTagSuffix(d.Transports), name, listen)
	}
	return fmt.Sprintf("%s (%s) already used by inbound %s on %s",
		port, transportTagSuffix(d.Transports), name, listen)
}

// defaultXrayAPIPort is the loopback port of the internal Xray API inbound
// (tag "api") seeded into the config template. Used as a fallback when the
// template can't be parsed.
const defaultXrayAPIPort = 62789

// reservedAPIPort returns the port of the internal Xray API inbound declared
// in the config template, falling back to defaultXrayAPIPort.
func reservedAPIPort() int {
	tmpl, _ := (&SettingService{}).GetXrayConfigTemplate()
	return templateAPIPort(tmpl)
}

func templateAPIPort(tmpl string) int {
	var parsed struct {
		Inbounds []struct {
			Port int    `json:"port"`
			Tag  string `json:"tag"`
		} `json:"inbounds"`
	}
	if json.Unmarshal([]byte(tmpl), &parsed) != nil {
		return defaultXrayAPIPort
	}
	for _, in := range parsed.Inbounds {
		if in.Tag == "api" && in.Port > 0 {
			return in.Port
		}
	}
	return defaultXrayAPIPort
}

// checkPortConflict reads outside any transaction; callers that must not race a
// concurrent create use checkPortConflictTx inside their own transaction.
func (s *InboundService) checkPortConflict(inbound *model.Inbound, ignoreId int) (*portConflictDetail, error) {
	return checkPortConflictTx(database.GetDB(), inbound, ignoreId)
}

func checkPortConflictTx(db *gorm.DB, inbound *model.Inbound, ignoreId int) (*portConflictDetail, error) {
	newBits := inboundTransports(inbound.Protocol, inbound.StreamSettings, inbound.Settings)
	if inbound.NodeID == nil && inbound.Port == 443 && newBits&transportTCP != 0 {
		var sites int64
		if err := db.Model(&model.Inbound{}).Where("site_state <> '' AND node_id IS NULL AND id <> ?", ignoreId).Count(&sites).Error; err != nil {
			return nil, err
		}
		if sites > 0 {
			return nil, errSitePort
		}
	}

	// The internal Xray API inbound (tag "api", loopback TCP) isn't a DB row,
	// so a local user inbound reusing its port would leave Xray binding the
	// port twice (#5304). Nodes run their own Xray, so this only applies to
	// the local panel.
	if inbound.NodeID == nil && inbound.Port == reservedAPIPort() &&
		newBits&transportTCP != 0 && listenOverlaps(loopbackBind, inboundBindAddr(inbound)) {
		return &portConflictDetail{
			Tag:        "api",
			Listen:     "127.0.0.1",
			Port:       inbound.Port,
			Transports: transportTCP,
		}, nil
	}

	// Egress SOCKS server holds loopback EgressPort when AWG outbounds are
	// active; conflict check prevents inbounds from colliding with it.
	if inbound.NodeID == nil && inbound.Port == amneziawgnet.EgressPort() &&
		newBits&transportTCP != 0 && listenOverlaps(loopbackBind, inboundBindAddr(inbound)) {
		return &portConflictDetail{
			Tag:        "amneziawg-egress",
			Listen:     "127.0.0.1",
			Port:       inbound.Port,
			Transports: transportTCP,
		}, nil
	}

	// The panel binds its web and subscription sockets before Xray starts, so an
	// inbound on either leaves Xray unable to listen at all.
	listeners, err := livePanelListeners()
	if err != nil {
		return nil, err
	}
	if held := panelListenerClaiming(listeners, inbound); held != nil {
		return held.conflict(), nil
	}

	// Local embedded inbounds reserve an automatically assigned Xray SOCKS relay port.
	if inbound.NodeID == nil && listenOverlaps(loopbackBind, inboundBindAddr(inbound)) {
		conflict, err := checkAmneziawgnetSocksConflict(db, inbound, ignoreId, newBits)
		if err != nil {
			return nil, err
		}
		if conflict != nil {
			return conflict, nil
		}
		conflict, err = checkTuicRelayConflict(db, inbound, ignoreId, newBits)
		if err != nil {
			return nil, err
		}
		if conflict != nil {
			return conflict, nil
		}
	}

	// The reverse direction, only meaningful once the id is known -- AddInbound
	// runs it after Save. Only a local row owns a relay slot (#6537 review).
	if inbound.NodeID == nil && inbound.Protocol == model.AmneziaWG && ignoreId > 0 && !amneziawgKernelMode(inbound) {
		if self := amneziawgnetSocksSelfConflict(inbound, ignoreId); self != "" {
			return nil, common.NewError(self)
		}
		conflict, err := checkAmneziawgnetSocksRelayCollision(db, ignoreId)
		if err != nil {
			return nil, err
		}
		if conflict != nil {
			return conflict, nil
		}
		conflict, err = checkAmneziawgnetSocksReverseConflict(db, ignoreId)
		if err != nil {
			return nil, err
		}
		if conflict != nil {
			return conflict, nil
		}
	}

	// A forwarded port is not a column and not a relay slot, so the query below
	// cannot see it either: the port is bound by the peer's forward listener.
	forwardedBy, err := amneziawgForwardedPortOwner(db, inbound, ignoreId)
	if err != nil {
		return nil, err
	}
	if forwardedBy != nil {
		forwardedBy.Transports = newBits
		return forwardedBy, nil
	}
	if inbound.NodeID == nil && inbound.Protocol == model.TUIC && ignoreId > 0 {
		if self := tuicRelaySelfConflict(inbound, ignoreId); self != "" {
			return nil, common.NewError(self)
		}
		conflict, err := checkTuicRelayCollision(db, ignoreId)
		if err != nil {
			return nil, err
		}
		if conflict != nil {
			return conflict, nil
		}
		conflict, err = checkTuicRelayReverseConflict(db, ignoreId)
		if err != nil {
			return nil, err
		}
		if conflict != nil {
			return conflict, nil
		}
	}

	var candidates []*model.Inbound
	q := db.Model(model.Inbound{}).Where("port = ?", inbound.Port)
	if ignoreId > 0 {
		q = q.Where("id != ?", ignoreId)
	}
	if err := q.Find(&candidates).Error; err != nil {
		return nil, err
	}

	for _, c := range candidates {
		if !sameNode(c.NodeID, inbound.NodeID) {
			continue
		}
		if !listenOverlaps(inboundBindAddr(c), inboundBindAddr(inbound)) {
			continue
		}
		existingBits := inboundTransports(c.Protocol, c.StreamSettings, c.Settings)
		shared := existingBits & newBits
		if shared == 0 {
			continue
		}
		return &portConflictDetail{
			InboundID:  c.Id,
			Remark:     c.Remark,
			Tag:        c.Tag,
			Listen:     c.Listen,
			Port:       c.Port,
			Transports: shared,
		}, nil
	}
	// The query above only sees inbound main ports. Sidecar auxiliary listeners
	// and loopback bridges are extra sockets that would otherwise collide at
	// runtime, where Xray can only log a warning and skip the bridge.
	return checkAuxiliaryPortConflicts(db, inbound, ignoreId)
}

// auxiliaryPortBinding is a socket a sidecar or routed bridge binds besides
// the inbound main port.
type auxiliaryPortBinding struct {
	port       int
	listen     bindAddr
	transports transportBits
	role       string
}

func (b auxiliaryPortBinding) name() string {
	if b.role == "" {
		return "port"
	}
	return b.role
}

func auxiliaryPortsOverlap(a, b auxiliaryPortBinding) bool {
	if a.port <= 0 || b.port <= 0 || a.port != b.port {
		return false
	}
	if a.transports&b.transports == 0 {
		return false
	}
	return listenOverlaps(a.listen, b.listen)
}

// splitListenAddr accepts host:port or a bare port.
func splitListenAddr(raw string) (string, int) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", 0
	}
	if host, portStr, err := net.SplitHostPort(raw); err == nil {
		port, _ := strconv.Atoi(portStr)
		return host, port
	}
	if port, err := strconv.Atoi(raw); err == nil {
		return "", port
	}
	return "", 0
}

// inboundAuxiliaryBindings returns the extra local sockets a sidecar or routed
// mtproto inbound binds. Sidecars exist only on the local panel, so remote node
// rows are ignored.
func inboundAuxiliaryBindings(inbound *model.Inbound) []auxiliaryPortBinding {
	if inbound == nil || inbound.NodeID != nil {
		return nil
	}
	var out []auxiliaryPortBinding
	add := func(port int, listen string, bits transportBits, role string) {
		if port <= 0 || bits == 0 {
			return
		}
		out = append(out, auxiliaryPortBinding{
			port:       port,
			listen:     bindAddr{listen: listen},
			transports: bits,
			role:       role,
		})
	}
	switch inbound.Protocol {
	case model.QWDTT, model.CSQTT, model.OLCRTC:
		inst, err := sidecar.InstanceFromInbound(inbound)
		if err != nil {
			return nil
		}
		switch inbound.Protocol {
		case model.QWDTT:
			if cfg := inst.QWDTT; cfg != nil {
				add(cfg.WGPort, "", transportUDP, "wgPort")
				if host, port := splitListenAddr(cfg.ListenRaw); port > 0 {
					add(port, host, transportUDP, "rawPort")
				} else if cfg.RawPort > 0 {
					add(cfg.RawPort, "", transportUDP, "rawPort")
				}
				if host, port := splitListenAddr(cfg.ListenDir); port > 0 {
					add(port, host, transportUDP, "directPort")
				}
			}
		case model.CSQTT:
			if cfg := inst.CSQTT; cfg != nil {
				add(cfg.WebPort, "", transportTCP, "webPort")
			}
		case model.OLCRTC:
			if inst.RouteThroughXray {
				add(inst.RouteXrayPort, "127.0.0.1", transportTCP, "routeXrayPort")
			}
		}
	case model.MTProto:
		var parsed struct {
			RouteThroughXray bool `json:"routeThroughXray"`
			RouteXrayPort    int  `json:"routeXrayPort"`
		}
		if json.Unmarshal([]byte(inbound.Settings), &parsed) != nil ||
			!parsed.RouteThroughXray || parsed.RouteXrayPort <= 0 {
			return nil
		}
		add(parsed.RouteXrayPort, "127.0.0.1", transportTCP, "routeXrayPort")
	}
	return out
}

// checkAuxiliaryPortConflicts validates every listener the saved inbound will
// actually bind: sidecar wgPort/rawPort/directPort/webPort, and the loopback
// bridge Xray creates for routed olcRTC/mtproto. A collision here used to be
// logged and skipped at Xray start, leaving the inbound silently unrouted.
func checkAuxiliaryPortConflicts(db *gorm.DB, inbound *model.Inbound, ignoreId int) (*portConflictDetail, error) {
	if inbound == nil || inbound.NodeID != nil {
		return nil, nil
	}
	extras := inboundAuxiliaryBindings(inbound)
	candidate := make([]auxiliaryPortBinding, 0, len(extras)+1)
	candidate = append(candidate, auxiliaryPortBinding{
		port:       inbound.Port,
		listen:     inboundBindAddr(inbound),
		transports: inboundTransports(inbound.Protocol, inbound.StreamSettings, inbound.Settings),
	})
	candidate = append(candidate, extras...)

	for i := range candidate {
		for j := i + 1; j < len(candidate); j++ {
			if !auxiliaryPortsOverlap(candidate[i], candidate[j]) {
				continue
			}
			return nil, common.NewErrorf(
				"%s %d overlaps this inbound's own %s %d",
				candidate[i].name(), candidate[i].port,
				candidate[j].name(), candidate[j].port)
		}
	}

	// A forwarded AmneziaWG peer port binds every interface, so it can take an
	// auxiliary sidecar port even though the main-port check already ran.
	for _, b := range extras {
		if b.port <= 0 {
			continue
		}
		probe := *inbound
		probe.Port = b.port
		owner, err := amneziawgForwardedPortOwner(db, &probe, ignoreId)
		if err != nil {
			return nil, err
		}
		if owner != nil {
			owner.Role = b.role
			owner.Transports = b.transports
			return owner, nil
		}
	}

	// Loopback listeners Xray owns without a database row.
	for _, b := range candidate {
		if auxiliaryPortsOverlap(b, auxiliaryPortBinding{
			port: reservedAPIPort(), listen: loopbackBind, transports: transportTCP,
		}) {
			return &portConflictDetail{
				Tag: "api", Listen: "127.0.0.1", Port: reservedAPIPort(), Transports: transportTCP,
				CandidateRole: b.role,
			}, nil
		}
		if auxiliaryPortsOverlap(b, auxiliaryPortBinding{
			port: amneziawgnet.EgressPort(), listen: loopbackBind, transports: transportTCP,
		}) {
			return &portConflictDetail{
				Tag: "amneziawg-egress", Listen: "127.0.0.1", Port: amneziawgnet.EgressPort(), Transports: transportTCP,
				CandidateRole: b.role,
			}, nil
		}
	}

	var rows []*model.Inbound
	q := db.Model(model.Inbound{}).Where("node_id IS NULL")
	if ignoreId > 0 {
		q = q.Where("id != ?", ignoreId)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		existing := make([]auxiliaryPortBinding, 0, 4)
		existing = append(existing, auxiliaryPortBinding{
			port:       row.Port,
			listen:     inboundBindAddr(row),
			transports: inboundTransports(row.Protocol, row.StreamSettings, row.Settings),
		})
		existing = append(existing, inboundAuxiliaryBindings(row)...)
		if row.Protocol == model.AmneziaWG && !amneziawgKernelMode(row) {
			existing = append(existing, auxiliaryPortBinding{
				port:       amneziawgnet.SOCKSPortForInbound(row.Id),
				listen:     loopbackBind,
				transports: transportTCP,
				role:       "WireGuard relay",
			})
		}
		if row.Protocol == model.TUIC {
			if _, ok := tuic.InstanceFromInbound(row); ok {
				existing = append(existing, auxiliaryPortBinding{
					port:       tuic.RelayPortForInbound(row.Id),
					listen:     loopbackBind,
					transports: transportTCP,
					role:       "TUIC relay",
				})
			}
		}
		for _, have := range existing {
			for _, want := range candidate {
				if !auxiliaryPortsOverlap(want, have) {
					continue
				}
				return &portConflictDetail{
					InboundID:     row.Id,
					Remark:        row.Remark,
					Tag:           row.Tag,
					Listen:        have.listen.listen,
					Port:          have.port,
					Role:          have.role,
					CandidateRole: want.role,
					Transports:    have.transports,
				}, nil
			}
		}
	}
	return nil, nil
}

// amneziawgForwardedPortOwner names the AmneziaWG row on the same host whose peer
// forwards inbound's port -- a bind on every interface that only the AWG side checked.
func amneziawgForwardedPortOwner(db *gorm.DB, inbound *model.Inbound, ignoreId int) (*portConflictDetail, error) {
	var rows []*model.Inbound
	q := db.Model(model.Inbound{}).Where("protocol = ?", model.AmneziaWG)
	if ignoreId > 0 {
		q = q.Where("id != ?", ignoreId)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if !sameNode(row.NodeID, inbound.NodeID) {
			continue
		}
		if amneziawgKernelMode(row) {
			continue
		}
		instance, ok := amneziawg.InstanceFromInbound(row)
		if !ok {
			continue
		}
		email, forwards := amneziawgnet.ForwardedPortOwner(instance, inbound.Port)
		if !forwards {
			continue
		}
		return &portConflictDetail{
			InboundID: row.Id,
			Remark:    row.Remark,
			Tag:       row.Tag,
			// the forward binds :port on every interface, wherever the
			// candidate asked to listen.
			Listen:      "",
			Port:        inbound.Port,
			ForwardedBy: email,
		}, nil
	}
	return nil, nil
}

// checkAmneziawgnetSocksConflict checks the embedded relay port each local row reserves.
func checkAmneziawgnetSocksConflict(db *gorm.DB, inbound *model.Inbound, ignoreId int, newBits transportBits) (*portConflictDetail, error) {
	// A disabled row still owns the slot its id derives: SetInboundEnable flips
	// the column with no port check, so enabling it later must not collide.
	var candidates []*model.Inbound
	q := db.Model(model.Inbound{}).Where("protocol = ? AND node_id IS NULL", model.AmneziaWG)
	if ignoreId > 0 {
		q = q.Where("id != ?", ignoreId)
	}
	if err := q.Find(&candidates).Error; err != nil {
		return nil, err
	}
	// The row reserves its slot before its first peer is added.
	for _, c := range candidates {
		if amneziawgKernelMode(c) {
			continue
		}
		if amneziawgnet.SOCKSPortForInbound(c.Id) != inbound.Port {
			continue
		}
		return &portConflictDetail{
			InboundID:  c.Id,
			Remark:     c.Remark,
			Tag:        c.Tag,
			Listen:     "127.0.0.1",
			Port:       inbound.Port,
			Transports: newBits,
		}, nil
	}
	return nil, nil
}

// checkAmneziawgnetSocksRelayCollision reports whether id's embedded relay port
// is already claimed by another local AmneziaWG inbound, including disabled rows.
func checkAmneziawgnetSocksRelayCollision(db *gorm.DB, id int) (*portConflictDetail, error) {
	relayPort := amneziawgnet.SOCKSPortForInbound(id)
	var candidates []*model.Inbound
	if err := db.Model(model.Inbound{}).
		Where("protocol = ? AND node_id IS NULL AND id != ?", model.AmneziaWG, id).
		Find(&candidates).Error; err != nil {
		return nil, err
	}
	for _, c := range candidates {
		if amneziawgKernelMode(c) {
			continue
		}
		if amneziawgnet.SOCKSPortForInbound(c.Id) != relayPort {
			continue
		}
		return &portConflictDetail{
			InboundID:  c.Id,
			Remark:     c.Remark,
			Tag:        c.Tag,
			Listen:     "127.0.0.1",
			Port:       relayPort,
			Relay:      true,
			Transports: transportTCP,
		}, nil
	}
	return nil, nil
}

// amneziawgnetSocksSelfConflict: a row's own WireGuard port vs the relay port its
// own id derives -- all three checks below exclude that id, so nothing else does.
func amneziawgnetSocksSelfConflict(inbound *model.Inbound, id int) string {
	if id <= 0 || inbound.NodeID != nil || amneziawgKernelMode(inbound) || !listenOverlaps(loopbackBind, inboundBindAddr(inbound)) {
		return ""
	}
	relayPort := amneziawgnet.SOCKSPortForInbound(id)
	if inbound.Port != relayPort {
		return ""
	}
	return fmt.Sprintf("WireGuard port %d is inbound #%d's own SOCKS5 relay port on 127.0.0.1; choose a different WireGuard port",
		relayPort, id)
}

// checkAmneziawgnetSocksReverseConflict mirrors checkAmneziawgnetSocksConflict:
// does id's own derived relay port collide with some other inbound's port.
func checkAmneziawgnetSocksReverseConflict(db *gorm.DB, id int) (*portConflictDetail, error) {
	relayPort := amneziawgnet.SOCKSPortForInbound(id)
	var candidates []*model.Inbound
	if err := db.Model(model.Inbound{}).
		Where("port = ? AND node_id IS NULL AND id != ?", relayPort, id).
		Find(&candidates).Error; err != nil {
		return nil, err
	}
	for _, c := range candidates {
		if amneziawgKernelMode(c) {
			continue
		}
		if !listenOverlaps(loopbackBind, inboundBindAddr(c)) {
			continue
		}
		return &portConflictDetail{
			InboundID:  c.Id,
			Remark:     c.Remark,
			Tag:        c.Tag,
			Listen:     c.Listen,
			Port:       relayPort,
			Relay:      true,
			Transports: transportTCP,
		}, nil
	}
	return relayPortForwardOwner(db, relayPort, id)
}

// relayPortForwardOwner asks the same of the forward listeners, which no port column
// shows: bound on every interface, one would be dialled in Xray's place by id's relay.
func relayPortForwardOwner(db *gorm.DB, relayPort, id int) (*portConflictDetail, error) {
	owner, err := amneziawgForwardedPortOwner(db, &model.Inbound{Port: relayPort}, id)
	if err != nil || owner == nil {
		return nil, err
	}
	owner.Relay = true
	owner.Transports = transportTCP
	return owner, nil
}

func checkTuicRelayConflict(db *gorm.DB, inbound *model.Inbound, ignoreId int, newBits transportBits) (*portConflictDetail, error) {
	var candidates []*model.Inbound
	q := db.Model(model.Inbound{}).Where("protocol = ? AND node_id IS NULL", model.TUIC)
	if ignoreId > 0 {
		q = q.Where("id != ?", ignoreId)
	}
	if err := q.Find(&candidates).Error; err != nil {
		return nil, err
	}
	for _, c := range candidates {
		if _, ok := tuic.InstanceFromInbound(c); !ok {
			continue
		}
		if tuic.RelayPortForInbound(c.Id) != inbound.Port {
			continue
		}
		return &portConflictDetail{
			InboundID:  c.Id,
			Remark:     c.Remark,
			Tag:        c.Tag,
			Listen:     "127.0.0.1",
			Port:       inbound.Port,
			Transports: newBits,
		}, nil
	}
	return nil, nil
}

func checkTuicRelayCollision(db *gorm.DB, id int) (*portConflictDetail, error) {
	relayPort := tuic.RelayPortForInbound(id)
	var candidates []*model.Inbound
	if err := db.Model(model.Inbound{}).
		Where("protocol = ? AND node_id IS NULL AND id != ?", model.TUIC, id).
		Find(&candidates).Error; err != nil {
		return nil, err
	}
	for _, c := range candidates {
		if tuic.RelayPortForInbound(c.Id) != relayPort {
			continue
		}
		return &portConflictDetail{
			InboundID:  c.Id,
			Remark:     c.Remark,
			Tag:        c.Tag,
			Listen:     "127.0.0.1",
			Port:       relayPort,
			Relay:      true,
			Transports: transportTCP,
		}, nil
	}
	return nil, nil
}

func tuicRelaySelfConflict(inbound *model.Inbound, id int) string {
	if id <= 0 || inbound.NodeID != nil || !listenOverlaps(loopbackBind, inboundBindAddr(inbound)) {
		return ""
	}
	relayPort := tuic.RelayPortForInbound(id)
	if inbound.Port != relayPort {
		return ""
	}
	return fmt.Sprintf("TUIC port %d is inbound #%d's own internal relay port on 127.0.0.1; choose a different TUIC port",
		relayPort, id)
}

func checkTuicRelayReverseConflict(db *gorm.DB, id int) (*portConflictDetail, error) {
	relayPort := tuic.RelayPortForInbound(id)
	var candidates []*model.Inbound
	if err := db.Model(model.Inbound{}).
		Where("port = ? AND node_id IS NULL AND id != ?", relayPort, id).
		Find(&candidates).Error; err != nil {
		return nil, err
	}
	for _, c := range candidates {
		if !listenOverlaps(loopbackBind, inboundBindAddr(c)) {
			continue
		}
		return &portConflictDetail{
			InboundID:  c.Id,
			Remark:     c.Remark,
			Tag:        c.Tag,
			Listen:     c.Listen,
			Port:       relayPort,
			Relay:      true,
			Transports: transportTCP,
		}, nil
	}
	return relayPortForwardOwner(db, relayPort, id)
}

func sameNode(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func baseInboundTag(port int) string {
	return fmt.Sprintf("in-%v", port)
}

func transportTagSuffix(b transportBits) string {
	switch b {
	case transportTCP:
		return "tcp"
	case transportUDP:
		return "udp"
	case transportTCP | transportUDP:
		return "tcpudp"
	}
	return "any"
}

// nodeTagPrefix scopes a tag to one remote node so the same listen+port
// can live on the central panel and on a node without bumping the global
// UNIQUE(inbounds.tag) constraint. nil → "" (local panel).
func nodeTagPrefix(nodeID *int) string {
	if nodeID == nil {
		return ""
	}
	return fmt.Sprintf("n%d-", *nodeID)
}

func composeInboundTag(port int, nodeID *int, bits transportBits) string {
	return nodeTagPrefix(nodeID) + baseInboundTag(port) + "-" + transportTagSuffix(bits)
}

func isAutoGeneratedTag(tag string, port int, nodeID *int, bits transportBits) bool {
	base := composeInboundTag(port, nodeID, bits)
	if tag == base {
		return true
	}
	suffix, ok := strings.CutPrefix(tag, base+"-")
	if !ok || suffix == "" {
		return false
	}
	for _, r := range suffix {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *InboundService) generateInboundTag(inbound *model.Inbound, ignoreId int) (string, error) {
	bits := inboundTransports(inbound.Protocol, inbound.StreamSettings, inbound.Settings)
	candidate := composeInboundTag(inbound.Port, inbound.NodeID, bits)
	exists, err := s.tagExists(candidate, ignoreId)
	if err != nil {
		return "", err
	}
	if !exists {
		return candidate, nil
	}

	for i := 2; i < 100; i++ {
		c := fmt.Sprintf("%s-%d", candidate, i)
		exists, err = s.tagExists(c, ignoreId)
		if err != nil {
			return "", err
		}
		if !exists {
			return c, nil
		}
	}
	return "", common.NewError("could not pick a unique inbound tag for port:", inbound.Port)
}

func (s *InboundService) resolveInboundTag(inbound *model.Inbound, ignoreId int) (string, error) {
	if inbound.Tag != "" {
		taken, err := s.tagExists(inbound.Tag, ignoreId)
		if err != nil {
			return "", err
		}
		if !taken {
			return inbound.Tag, nil
		}
	}
	return s.generateInboundTag(inbound, ignoreId)
}

func (s *InboundService) tagExists(tag string, ignoreId int) (bool, error) {
	reserved, err := templateInboundTags()
	if err != nil {
		return false, err
	}
	if _, exists := reserved[tag]; exists {
		return true, nil
	}
	db := database.GetDB()
	q := db.Model(model.Inbound{}).Where("tag = ?", tag)
	if ignoreId > 0 {
		q = q.Where("id != ?", ignoreId)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func templateInboundTags() (map[string]struct{}, error) {
	raw, err := (&SettingService{}).GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Inbounds []struct {
			Tag string `json:"tag"`
		} `json:"inbounds"`
		API struct {
			Tag string `json:"tag"`
		} `json:"api"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, err
	}
	tags := map[string]struct{}{"api": {}}
	if cfg.API.Tag != "" {
		tags[cfg.API.Tag] = struct{}{}
	}
	for _, inbound := range cfg.Inbounds {
		if inbound.Tag != "" {
			tags[inbound.Tag] = struct{}{}
		}
	}
	return tags, nil
}
