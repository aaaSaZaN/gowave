package subtpl

import (
	"strings"
	"testing"

	"gowave/internal/subtpl/ojson"
)

func TestConditionalHostMapper(t *testing.T) {
	mapper := parseMapperObject(t, `{"base64":[
		{"op":"set","to":"key.with.dot","value":"literal"},
		{"op":"copy","from":"$self.key.with.dot","to":"copy"},
		{"op":"pick","to":"sample","values":["prefix-{range:007-007}"],"when":{
			"srrRule":["Selected"],"match":[
				{"path":"$host.metadata.tags","contains":"cdn"},
				{"path":"streamSettings.security","in":["tls","reality"]},
				{"path":"$self.copy","equals":"literal"},
				{"path":"$self.missing","exists":false}
			]
		}},
		{"op":"set","to":"forbidden","value":"yes","when":{"match":[{"path":"$host.metadata.rawInbound","exists":false}]}},
		{"op":"unset","to":"key.with.dot","when":{"match":[{"path":"$self.copy","contains":"eral"}]}},
		{"op":"copy","from":"$self.address","to":"$link.remark","when":{"srrRule":["Selected"]}}
	]}`)
	host := &Host{
		Address: "example.com", Port: 443, Remark: "original", Tags: []string{"cdn"}, Mapper: mapper,
		RawInbound: parseMapperObject(t, `{"protocol":"vless","settings":{},"streamSettings":{"network":"tcp","security":"tls"}}`),
	}
	resolve := ResolveOptions{Settings: &Settings{}, Hosts: []*Host{host}, User: &User{VlessUUID: "11111111-2222-4333-8444-555555555555"}}
	for _, tt := range []struct {
		rule string
		want string
	}{
		{"Selected", "copy=literal&sample=prefix-007#example.com"},
		{"Other", "copy=literal#original"},
		{"", "copy=literal#original"},
	} {
		t.Run(tt.rule, func(t *testing.T) {
			resolve.MatchedRuleName = tt.rule
			output := GenerateLinks(ResolveProxyConfig(resolve), false, false)
			if !strings.HasSuffix(output, tt.want) || strings.Contains(output, "key.with.dot") || strings.Contains(output, "forbidden") {
				t.Fatalf("link %q does not match expected suffix %q", output, tt.want)
			}
		})
	}
}

func TestMasqueResolvedConfigAndXrayOutput(t *testing.T) {
	hostPath := "/override"
	host := &Host{
		Address: "example.com", Port: 443, Remark: "masque", Path: &hostPath,
		MuxParams: ojson.New("enabled", true),
		RawInbound: parseMapperObject(t, `{"protocol":"masque","settings":{},"streamSettings":{
			"network":"masque","security":"tls","masqueSettings":{"host":"front.example","path":"/inbound"}
		}}`),
	}
	resolve := ResolveOptions{
		Settings: &Settings{}, Hosts: []*Host{host},
		User: &User{ID: 42, VlessUUID: "11111111-2222-4333-8444-555555555555"},
	}
	resolved := ResolveProxyConfig(resolve)
	if len(resolved) != 1 {
		t.Fatalf("resolved %d hosts, want 1", len(resolved))
	}
	raw := ojson.Stringify(resolved[0].Object())
	want := `"transportOptions":{"host":"front.example","path":"/override","user":"42","pass":"11111111-2222-4333-8444-555555555555"}`
	if !strings.Contains(raw, `"protocol":"masque","protocolOptions":{}`) || !strings.Contains(raw, want) {
		t.Fatalf("invalid resolved config: %s", raw)
	}
	xray := GenerateXrayJSON(XrayJSONParams{Hosts: resolved, Template: ojson.New()})
	want = `"masqueSettings":{"host":"front.example","path":"/override","user":"42","pass":"11111111-2222-4333-8444-555555555555"}`
	if !strings.Contains(xray, want) || strings.Contains(xray, `"mux":`) {
		t.Fatalf("invalid Xray config: %s", xray)
	}
	if links := GenerateLinks(resolved, false, false); links != "" {
		t.Fatalf("unexpected share link: %s", links)
	}
	host.SecurityLayer = "NONE"
	if got := ResolveProxyConfig(resolve); len(got) != 0 {
		t.Fatalf("resolved %d MASQUE hosts without TLS", len(got))
	}
}

func parseMapperObject(t *testing.T, data string) *ojson.Object {
	t.Helper()
	value, err := ojson.Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	return value.(*ojson.Object)
}

func TestXrayJSONFlatSettings(t *testing.T) {
	for _, tc := range []struct{ protocol, want string }{
		{"vless", `{"address":"example.org","port":443,"id":"route-id","encryption":"custom","flow":"xtls-rprx-vision","email":"route-id"}`},
		{"trojan", `{"address":"example.org","port":443,"password":"secret"}`},
		{"shadowsocks", `{"address":"example.org","port":443,"password":"secret","method":"aes-128-gcm","uot":true,"UoTVersion":2}`},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			host := &Resolved{Protocol: tc.protocol, Address: "example.org", Port: 443, ID: "route-id", Encryption: "custom", Flow: "xtls-rprx-vision", Password: "secret", Method: "aes-128-gcm", UoT: true, UoTVersion: 2}
			if tc.protocol == "vless" {
				host.Mapper = parseMapperObject(t, `{"xrayJson":[{"op":"copy","from":"$self.settings.vnext[0].users[0].id","to":"settings.vnext[0].users[0].email"}]}`)
			}
			body := GenerateXrayJSON(XrayJSONParams{Hosts: []*Resolved{host}, Template: ojson.New()})
			settings := get(ojson.MustParse(body), "0", "outbounds", "0", "settings")
			if got := ojson.Stringify(settings); got != tc.want {
				t.Fatalf("settings %s, want %s", got, tc.want)
			}
		})
	}
}
