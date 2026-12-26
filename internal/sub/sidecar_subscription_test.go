package sub

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// A subscription whose only inbound is a sidecar used to 404 because the
// getInboundsBySubId query only listed Xray protocols. Sidecar-only clients
// must resolve their inbound so sidecar.LinkFor can append qwdtt/olcrtc/csqtt
// links to the URI subscription.
func TestGetInboundsBySubIdIncludesSidecars(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	db := database.GetDB()

	for _, protocol := range []model.Protocol{model.QWDTT, model.OLCRTC, model.CSQTT} {
		inbound := &model.Inbound{Tag: "tag-" + string(protocol), Protocol: protocol, Enable: true, Port: 56000, Settings: `{}`}
		if err := db.Create(inbound).Error; err != nil {
			t.Fatalf("create %s inbound: %v", protocol, err)
		}
		rec := &model.ClientRecord{Email: string(protocol) + "@example.com", SubID: "sub-" + string(protocol), Enable: true}
		if err := db.Create(rec).Error; err != nil {
			t.Fatalf("create %s client: %v", protocol, err)
		}
		if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: inbound.Id}).Error; err != nil {
			t.Fatalf("link %s client: %v", protocol, err)
		}
	}

	svc := &SubService{}
	for _, protocol := range []model.Protocol{model.QWDTT, model.OLCRTC, model.CSQTT} {
		got, err := svc.getInboundsBySubId("sub-" + string(protocol))
		if err != nil {
			t.Fatalf("getInboundsBySubId(%s): %v", protocol, err)
		}
		if len(got) != 1 || got[0].Protocol != protocol {
			t.Fatalf("getInboundsBySubId(%s) = %+v, want one %s inbound", protocol, got, protocol)
		}
	}
}

func TestSidecarJSONProfilePreservesAccessFields(t *testing.T) {
	for _, tc := range []struct {
		link string
		want map[string]any
	}{
		{
			link: "qwdtt://config?peer=%5B2001%3Adb8%3A%3A3%5D%3A56000&pass=key%2Bvalue&name=Test+name&workers=18&port=9000&hashes=hash-a%2Chash-b&dk=fixture",
			want: map[string]any{
				"type": "qwdtt", "peer": "[2001:db8::3]:56000", "password": "key+value", "name": "Test name", "tag": "Test name",
				"workers": float64(18), "port": float64(9000), "hashes": "hash-a,hash-b", "dk": "fixture",
			},
		},
		{
			link: "csqtt://connect?v=2&host=vpn.example.test&peer=46000&password=key%2Bvalue&hashes=first+second%2Bpart&name=Test+name",
			want: map[string]any{
				"type": "csqtt", "server": "vpn.example.test", "server_port": float64(46000), "password": "key+value", "name": "Test name", "tag": "Test name",
				"hashes": []any{"first", "second+part"}, "hash_source": "manual",
			},
		},
	} {
		t.Run(tc.want["type"].(string), func(t *testing.T) {
			var got map[string]any
			if err := json.Unmarshal(sidecarJSONProfile(tc.link), &got); err != nil {
				t.Fatal(err)
			}
			tc.want["link"] = tc.link
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("profile = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// qWDTT/olcRTC/CSQTT keep their credentials on the inbound, so the direct
// Links tab must work even when no client rows are attached.
func TestInboundLinksSidecarWithoutClients(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))

	inbound := &model.Inbound{
		Tag:      "qwdtt-clientless",
		Protocol: model.QWDTT,
		Enable:   true,
		Port:     56000,
		Settings: `{"sidecar":{"listenAddr":"0.0.0.0:56000","mainPassword":"secret","subHost":"vpn.example.com:56000"}}`,
	}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}

	links := (&SubService{}).inboundLinks(inbound)
	if len(links) != 1 {
		t.Fatalf("inboundLinks() = %q, want one qwdtt link", links)
	}
	if !strings.HasPrefix(links[0], "qwdtt://config?") ||
		!strings.Contains(links[0], "peer=vpn.example.com%3A56000") ||
		!strings.Contains(links[0], "pass=secret") {
		t.Fatalf("inboundLinks() = %q, want peer/pass from inbound settings", links[0])
	}
}

func TestSidecarSubscriptionFormatsAreIndependent(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_TYPE", "sqlite")
	t.Setenv("XUI_DB_FOLDER", dbDir)
	dbtest.InitDB(t, filepath.Join(dbDir, "x-ui.db"))
	db := database.GetDB()

	key := strings.Repeat("ab", 32)
	inbound := &model.Inbound{
		Tag:      "in-0-any",
		Remark:   "new",
		Protocol: model.OLCRTC,
		Enable:   true,
		Port:     0,
		Settings: `{"clients":[{"email":"Me","password":"pw","enable":true}],"sidecar":{"provider":"vkcalls","roomId":"https://vk.ru/call/join/room1","cryptoKey":"` + key + `","transport":"vp8channel"}}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("create olcrtc inbound: %v", err)
	}
	rec := &model.ClientRecord{Email: "Me", SubID: "sub-sidecar", Enable: true}
	if err := db.Create(rec).Error; err != nil {
		t.Fatalf("create client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: rec.Id, InboundId: inbound.Id}).Error; err != nil {
		t.Fatalf("link client: %v", err)
	}

	seedFlowInbound(t, rec.SubID, "mixed", 4601, wsTLSStream)
	router := gin.New()
	controller := NewSUBController(router.Group("/"),
		WithSUBPath("/fixtures/raw/"),
		WithSUBJsonPath("/fixtures/json/"),
		WithSUBJsonEnabled(true),
	)
	t.Cleanup(controller.Close)

	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		return response
	}
	checkJSON := func(t *testing.T, response *httptest.ResponseRecorder, includeSidecar bool) {
		t.Helper()
		if response.Code != http.StatusOK {
			t.Fatalf("JSON response (%d) = %q, want 200", response.Code, response.Body.String())
		}
		type profile struct {
			Type      string
			Name      string
			Link      string
			Outbounds []struct{ Protocol string }
		}
		if !includeSidecar {
			var config profile
			if err := json.Unmarshal(response.Body.Bytes(), &config); err != nil {
				t.Fatalf("JSON response = %q, want a single Xray config: %v", response.Body.String(), err)
			}
			if config.Type != "" || len(config.Outbounds) == 0 || config.Outbounds[0].Protocol != "vless" {
				t.Fatalf("JSON response = %q, want only the VLESS config", response.Body.String())
			}
			return
		}
		var configs []profile
		if err := json.Unmarshal(response.Body.Bytes(), &configs); err != nil {
			t.Fatalf("JSON response = %q, want a mixed config array: %v", response.Body.String(), err)
		}
		if len(configs) != 2 || len(configs[0].Outbounds) == 0 || configs[0].Outbounds[0].Protocol != "vless" {
			t.Fatalf("JSON response = %q, want the VLESS config followed by the olcRTC profile", response.Body.String())
		}
		if sidecar := configs[1]; sidecar.Type != "olcrtc" || sidecar.Name != "new" || !strings.HasSuffix(sidecar.Link, "#"+key+"$new") {
			t.Fatalf("JSON profile = %+v, want a named olcRTC profile with its link", sidecar)
		}
	}
	for _, tc := range []struct {
		name         string
		raw, json    bool
		saveSettings bool
	}{
		{name: "both enabled by default", raw: true, json: true},
		{name: "both explicitly disabled", saveSettings: true},
		{name: "only ordinary", raw: true, saveSettings: true},
		{name: "only JSON", json: true, saveSettings: true},
		{name: "both enabled", raw: true, json: true, saveSettings: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.saveSettings {
				for setting, enabled := range map[string]bool{"subIncludeSidecars": tc.raw, "subJsonIncludeSidecars": tc.json} {
					value := strconv.FormatBool(enabled)
					row := model.Setting{Key: setting}
					if err := db.Where("key = ?", setting).Assign(model.Setting{Value: value}).FirstOrCreate(&row).Error; err != nil {
						t.Fatal(err)
					}
				}
			}
			raw := request("/fixtures/raw/" + rec.SubID)
			body, err := base64.StdEncoding.DecodeString(raw.Body.String())
			if raw.Code != http.StatusOK || err != nil || !strings.HasPrefix(string(body), "vless://") {
				t.Fatalf("ordinary response (%d) = %q, want base64-encoded VLESS, decode error %v", raw.Code, raw.Body.String(), err)
			}
			if got := strings.Contains(string(body), "#"+key+"$new"); got != tc.raw {
				t.Fatalf("ordinary decoded response = %q, want sidecar %t", body, tc.raw)
			}
			jsonPath := "/fixtures/json/" + rec.SubID
			checkJSON(t, request(jsonPath), tc.json)
			download := request(jsonPath + "?view=raw")
			checkJSON(t, download, tc.json)
			if got := download.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
				t.Fatalf("JSON download Content-Type = %q, want application/json", got)
			}

			links, err := NewLinkProvider().SubLinksForSubId("sub.example.com", rec.SubID)
			if err != nil || len(links) != 2 || !strings.HasSuffix(links[1], "#"+key+"$new") {
				t.Fatalf("panel QR links = %q, error %v", links, err)
			}
		})
	}
	if response := request("/throne/" + rec.SubID); response.Code != http.StatusNotFound {
		t.Fatalf("old subscription route = %d, want 404", response.Code)
	}
}
