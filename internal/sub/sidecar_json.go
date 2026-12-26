package sub

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/util/json_util"
)

// Rawline reads native profiles alongside Xray configs in the same JSON feed.
func sidecarJSONProfile(link string) json_util.RawMessage {
	scheme, body, ok := strings.Cut(link, "://")
	if !ok {
		return nil
	}
	profile := map[string]any{"type": scheme, "link": link}
	switch scheme {
	case "olcrtc":
		if !addOLCRTCJSONFields(profile, body) {
			return nil
		}
	case "qwdtt", "csqtt":
		_, query, _ := strings.Cut(body, "?")
		values, err := url.ParseQuery(query)
		if err != nil {
			return nil
		}
		profile["name"] = values.Get("name")
		profile["tag"] = values.Get("name")
		if scheme == "qwdtt" {
			profile["peer"] = values.Get("peer")
			profile["password"] = values.Get("pass")
			for _, key := range []string{"hashes", "dk"} {
				if values.Has(key) {
					profile[key] = values.Get(key)
				}
			}
			for _, key := range []string{"port", "workers"} {
				if n, err := strconv.Atoi(values.Get(key)); err == nil {
					profile[key] = n
				}
			}
		} else {
			port, err := strconv.Atoi(values.Get("peer"))
			if err != nil {
				return nil
			}
			profile["server"] = values.Get("host")
			profile["server_port"] = port
			profile["password"] = values.Get("password")
			if callHashes := values.Get("hashes"); callHashes != "" {
				profile["hashes"] = strings.Fields(callHashes)
				profile["hash_source"] = "manual"
			}
		}
	default:
		return nil
	}
	encoded, _ := json.Marshal(profile)
	return encoded
}

func addOLCRTCJSONFields(profile map[string]any, body string) bool {
	provider, rest, ok := strings.Cut(body, "?")
	if !ok {
		return false
	}
	spec, roomAndKey, ok := strings.Cut(rest, "@")
	hash := strings.LastIndexByte(roomAndKey, '#')
	if !ok || hash < 0 {
		return false
	}
	room := roomAndKey[:hash]
	if !strings.Contains(room, "://") {
		if decoded, err := url.PathUnescape(room); err == nil {
			room = decoded
		}
	}
	key, name, _ := strings.Cut(roomAndKey[hash+1:], "$")
	name, _ = url.PathUnescape(name)
	transport, params, hasParams := strings.Cut(spec, "<")
	profile["provider"] = provider
	profile["transport"] = transport
	profile["room"] = room
	profile["key"] = key
	profile["name"] = name
	if hasParams {
		values, err := url.ParseQuery(strings.TrimSuffix(params, ">"))
		if err != nil {
			return false
		}
		options := make(map[string]string, len(values))
		for key := range values {
			if key == "vk_auth" {
				profile[key] = values.Get(key)
				continue
			}
			options[key] = values.Get(key)
		}
		profile["options"] = options
	}
	return true
}
