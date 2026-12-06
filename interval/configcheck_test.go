package interval

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// appConfig 是 App 合并后写出的配置的形状：节点、DNS、路由来自订阅，
// 其余部分由 App 决定。检查必须放行它。
const appConfig = `{
  "log": {"disabled": false, "level": "info", "timestamp": true},
  "dns": {"servers": [{"type": "local", "tag": "local"}], "final": "local"},
  "http_clients": [{"tag": "default"}],
  "inbounds": [
    {"type": "tun", "tag": "tun", "address": ["172.19.0.1/30"], "auto_route": true},
    {"type": "mixed", "tag": "mixed", "listen": "127.0.0.1", "listen_port": 8895}
  ],
  "outbounds": [
    {"type": "selector", "tag": "proxy", "outbounds": ["node-a", "direct"]},
    {"type": "vless", "tag": "node-a", "server": "example.com", "server_port": 443,
     "uuid": "00000000-0000-0000-0000-000000000000",
     "transport": {"type": "ws", "headers": {"Host": "example.com"}}},
    {"type": "direct", "tag": "direct"}
  ],
  "route": {"rules": [{"action": "sniff"}], "final": "proxy",
    "rule_set": [{"tag": "geoip-cn", "type": "local", "format": "binary", "path": "geoip-cn.srs"}]},
  "experimental": {
    "cache_file": {"enabled": true, "store_fakeip": true},
    "clash_api": {"external_controller": "127.0.0.1:9090", "secret": "example"}
  }
}`

// withChange 解析 appConfig，交给 change 修改后重新编码。
func withChange(t *testing.T, change func(cfg map[string]any)) []byte {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal([]byte(appConfig), &cfg); err != nil {
		t.Fatalf("parse appConfig: %v", err)
	}
	change(cfg)
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return body
}

func section(cfg map[string]any, name string) map[string]any {
	return cfg[name].(map[string]any)
}

func listItem(cfg map[string]any, name string, index int) map[string]any {
	return cfg[name].([]any)[index].(map[string]any)
}

func writeConfig(t *testing.T, body []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "using_config.json")
	if err := os.WriteFile(path, body, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadCheckedConfigAcceptsAppConfig(t *testing.T) {
	body, err := loadCheckedConfig(writeConfig(t, []byte(appConfig)))
	if err != nil {
		t.Fatalf("App 生成的配置应通过检查: %v", err)
	}
	// 交给内核的内容与原配置等价
	var got, want any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("输出不是合法 JSON: %v", err)
	}
	_ = json.Unmarshal([]byte(appConfig), &want)
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("输出与原配置不等价\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestLoadCheckedConfigKeepsLargeNumbers(t *testing.T) {
	body := withChange(t, func(cfg map[string]any) {
		listItem(cfg, "inbounds", 1)["listen_port"] = json.Number("9007199254740993")
	})
	out, err := loadCheckedConfig(writeConfig(t, body))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(string(out), "9007199254740993") {
		t.Fatalf("数字精度丢失: %s", out)
	}
}

func TestLoadCheckedConfigRejects(t *testing.T) {
	cases := []struct {
		name   string
		change func(cfg map[string]any)
	}{
		{"未知顶层段", func(cfg map[string]any) {
			cfg["endpoints"] = []any{map[string]any{"type": "example", "tag": "ep"}}
		}},
		{"顶层段大小写变体", func(cfg map[string]any) {
			cfg["Services"] = []any{}
		}},
		{"日志写文件", func(cfg map[string]any) {
			section(cfg, "log")["output"] = "box.log"
		}},
		{"日志写文件（大小写变体）", func(cfg map[string]any) {
			section(cfg, "log")["Output"] = "box.log"
		}},
		{"缓存文件指定路径", func(cfg map[string]any) {
			section(section(cfg, "experimental"), "cache_file")["path"] = "cache.db"
		}},
		{"experimental 里的其他功能", func(cfg map[string]any) {
			section(cfg, "experimental")["v2ray_api"] = map[string]any{"listen": "127.0.0.1:8080"}
		}},
		{"Clash API 下载网页面板", func(cfg map[string]any) {
			section(section(cfg, "experimental"), "clash_api")["external_ui"] = "ui"
		}},
		{"Clash API 对外监听", func(cfg map[string]any) {
			section(section(cfg, "experimental"), "clash_api")["external_controller"] = "0.0.0.0:9090"
		}},
		{"Clash API 只写端口（监听全部地址）", func(cfg map[string]any) {
			section(section(cfg, "experimental"), "clash_api")["external_controller"] = ":9090"
		}},
		{"tun、mixed 以外的入站", func(cfg map[string]any) {
			cfg["inbounds"] = append(cfg["inbounds"].([]any),
				map[string]any{"type": "socks", "tag": "in", "listen": "127.0.0.1", "listen_port": 1080})
		}},
		{"mixed 对外监听", func(cfg map[string]any) {
			listItem(cfg, "inbounds", 1)["listen"] = "0.0.0.0"
		}},
		{"mixed 没写监听地址", func(cfg map[string]any) {
			delete(listItem(cfg, "inbounds", 1), "listen")
		}},
		{"键名用非 ASCII 的同形字母", func(cfg map[string]any) {
			listItem(cfg, "inbounds", 1)["li\u017Ften"] = "0.0.0.0"
		}},
		{"出站里的键大小写变体", func(cfg map[string]any) {
			listItem(cfg, "outbounds", 2)["Type"] = "example"
		}},
		{"不支持的出站类型", func(cfg map[string]any) {
			cfg["outbounds"] = append(cfg["outbounds"].([]any),
				map[string]any{"type": "example", "tag": "x"})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := loadCheckedConfig(writeConfig(t, withChange(t, c.change))); err == nil {
				t.Fatal("应拒绝这份配置")
			}
		})
	}
}

func TestLoadCheckedConfigAcceptsLoopbackVariants(t *testing.T) {
	for _, listen := range []string{"127.0.0.1", "::1"} {
		body := withChange(t, func(cfg map[string]any) {
			listItem(cfg, "inbounds", 1)["listen"] = listen
			section(section(cfg, "experimental"), "clash_api")["external_controller"] = "[::1]:9090"
		})
		if _, err := loadCheckedConfig(writeConfig(t, body)); err != nil {
			t.Fatalf("监听 %s 应放行: %v", listen, err)
		}
	}
}

func TestLoadCheckedConfigRejectsInvalidJSON(t *testing.T) {
	if _, err := loadCheckedConfig(writeConfig(t, []byte(`{"log": {}`))); err == nil {
		t.Fatal("不完整的 JSON 应被拒绝")
	}
	if _, err := loadCheckedConfig(writeConfig(t, []byte(`{"log": {}} {"log": {"output": "x"}}`))); err == nil {
		t.Fatal("后面跟着第二个 JSON 值的内容应被拒绝")
	}
	// 顶层必须是对象：null 解码后是空 map，不能当成「全部缺省」放行
	for _, body := range []string{`null`, `[]`, `"x"`, `1`} {
		if out, err := loadCheckedConfig(writeConfig(t, []byte(body))); err == nil {
			t.Fatalf("顶层不是对象的配置 %s 应被拒绝，实际交给内核 %s", body, out)
		}
	}
	if _, err := loadCheckedConfig(writeConfig(t, []byte(`{}`))); err != nil {
		t.Fatalf("空对象应放行: %v", err)
	}
}

// expectRejected 要求配置被拒绝，且错误文本含 want，证明是预期的那条规则拒绝的
func expectRejected(t *testing.T, body []byte, want string) {
	t.Helper()
	_, err := loadCheckedConfig(writeConfig(t, body))
	if err == nil {
		t.Fatalf("应拒绝这份配置（期望错误含 %q）", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("拒绝原因不对：期望错误含 %q，实际 %v", want, err)
	}
}

func expectAccepted(t *testing.T, body []byte) {
	t.Helper()
	if _, err := loadCheckedConfig(writeConfig(t, body)); err != nil {
		t.Fatalf("这份配置应放行: %v", err)
	}
}

func TestLoadCheckedConfigInboundTLS(t *testing.T) {
	acme := map[string]any{
		"enabled":     true,
		"server_name": "example.com",
		"acme":        map[string]any{"domain": []any{"example.com"}, "data_directory": "acme"},
	}
	rejects := []struct {
		name  string
		index int
		key   string
		value any
		want  string
	}{
		{"mixed 带 acme 证书", 1, "tls", acme, "inbounds[1].tls"},
		{"mixed 带空 tls 对象", 1, "tls", map[string]any{}, "inbounds[1].tls"},
		{"mixed 的 tls 不是对象", 1, "tls", true, "inbounds[1].tls"},
		{"tun 带 tls", 0, "tls", acme, "inbounds[0].tls"},
		{"入站 tls 键名大小写变体", 1, "Tls", acme, `"Tls"`},
		{"入站 tls 键名全大写", 0, "TLS", acme, `"TLS"`},
	}
	for _, c := range rejects {
		t.Run(c.name, func(t *testing.T) {
			expectRejected(t, withChange(t, func(cfg map[string]any) {
				listItem(cfg, "inbounds", c.index)[c.key] = c.value
			}), c.want)
		})
	}
	t.Run("mixed 的 tls 为 null", func(t *testing.T) {
		expectAccepted(t, withChange(t, func(cfg map[string]any) {
			listItem(cfg, "inbounds", 1)["tls"] = nil
		}))
	})
}

func TestLoadCheckedConfigNetns(t *testing.T) {
	ntp := func(cfg map[string]any) map[string]any {
		object := map[string]any{"enabled": true, "server": "time.example.com"}
		cfg["ntp"] = object
		return object
	}
	rejects := []struct {
		name   string
		change func(cfg map[string]any)
		want   string
	}{
		{"mixed 入站", func(cfg map[string]any) {
			listItem(cfg, "inbounds", 1)["netns"] = "/run/netns/example"
		}, "inbounds[1].netns"},
		{"tun 入站", func(cfg map[string]any) {
			listItem(cfg, "inbounds", 0)["netns"] = "example"
		}, "inbounds[0].netns"},
		{"出站拨号字段", func(cfg map[string]any) {
			listItem(cfg, "outbounds", 1)["netns"] = "example"
		}, "outbounds[1].netns"},
		{"DNS 服务器", func(cfg map[string]any) {
			listItem(section(cfg, "dns"), "servers", 0)["netns"] = "example"
		}, "dns.servers[0].netns"},
		{"DNS 服务器里的大小写变体", func(cfg map[string]any) {
			listItem(section(cfg, "dns"), "servers", 0)["NetNS"] = "example"
		}, "dns.servers[0].NetNS"},
		{"ntp", func(cfg map[string]any) {
			ntp(cfg)["netns"] = "example"
		}, "ntp.netns"},
		{"http_clients", func(cfg map[string]any) {
			listItem(cfg, "http_clients", 0)["netns"] = "example"
		}, "http_clients[0].netns"},
		{"路由内部的嵌套对象", func(cfg map[string]any) {
			listItem(section(cfg, "route"), "rule_set", 0)["download_detour"] =
				map[string]any{"netns": "example"}
		}, "route.rule_set[0].download_detour.netns"},
		{"出站的 protect_path", func(cfg map[string]any) {
			listItem(cfg, "outbounds", 1)["protect_path"] = "/tmp/example.sock"
		}, "outbounds[1].protect_path"},
		{"DNS 服务器的 protect_path（大小写变体）", func(cfg map[string]any) {
			listItem(section(cfg, "dns"), "servers", 0)["Protect_Path"] = "/tmp/example.sock"
		}, "dns.servers[0].Protect_Path"},
	}
	for _, c := range rejects {
		t.Run(c.name, func(t *testing.T) {
			expectRejected(t, withChange(t, c.change), c.want)
		})
	}
	for _, value := range []any{"", nil} {
		t.Run("netns 和 protect_path 没有取值时放行", func(t *testing.T) {
			expectAccepted(t, withChange(t, func(cfg map[string]any) {
				listItem(cfg, "inbounds", 1)["netns"] = value
				listItem(cfg, "inbounds", 1)["protect_path"] = value
				listItem(section(cfg, "dns"), "servers", 0)["netns"] = value
				listItem(section(cfg, "dns"), "servers", 0)["Protect_Path"] = value
			}))
		})
	}
}

func TestLoadCheckedConfigNTP(t *testing.T) {
	withNTP := func(change func(ntp map[string]any)) []byte {
		return withChange(t, func(cfg map[string]any) {
			ntp := map[string]any{
				"enabled":     true,
				"server":      "time.example.com",
				"server_port": 123,
				"interval":    "30m",
			}
			change(ntp)
			cfg["ntp"] = ntp
		})
	}
	accepts := []struct {
		name   string
		change func(ntp map[string]any)
	}{
		{"只供内核自己取时间", func(ntp map[string]any) {}},
		{"write_to_system 为 false", func(ntp map[string]any) { ntp["write_to_system"] = false }},
		{"write_to_system 为 null", func(ntp map[string]any) { ntp["write_to_system"] = nil }},
	}
	for _, c := range accepts {
		t.Run(c.name, func(t *testing.T) {
			expectAccepted(t, withNTP(c.change))
		})
	}
	rejects := []struct {
		name string
		body []byte
		want string
	}{
		{"写系统时钟", withNTP(func(ntp map[string]any) { ntp["write_to_system"] = true }), "ntp.write_to_system"},
		{"write_to_system 是字符串", withNTP(func(ntp map[string]any) { ntp["write_to_system"] = "true" }), "ntp.write_to_system"},
		{"write_to_system 是数字", withNTP(func(ntp map[string]any) { ntp["write_to_system"] = 1 }), "ntp.write_to_system"},
		{"write_to_system 大小写变体", withNTP(func(ntp map[string]any) { ntp["Write_To_System"] = true }), `"Write_To_System"`},
		{"ntp 不是对象", withChange(t, func(cfg map[string]any) { cfg["ntp"] = true }), "ntp must be an object"},
		{"certificate 段仍不放行", withChange(t, func(cfg map[string]any) {
			cfg["certificate"] = map[string]any{"store": "system"}
		}), `"certificate"`},
	}
	for _, c := range rejects {
		t.Run(c.name, func(t *testing.T) {
			expectRejected(t, c.body, c.want)
		})
	}
}

// 同一对象里折叠后相同的两个键，内核解码时后出现的生效，重新编码会按键排序，
// 可能换掉生效的那一个，所以直接拒绝。是否算冲突要与 strings.EqualFold 一致。
func TestLoadCheckedConfigFoldConflicts(t *testing.T) {
	expectRejected(t, withChange(t, func(cfg map[string]any) {
		section(cfg, "route")["Final"] = "direct"
	}), "duplicate key")
	expectRejected(t, withChange(t, func(cfg map[string]any) {
		listItem(section(cfg, "dns"), "servers", 0)["ſerver"] = "example.com"
		listItem(section(cfg, "dns"), "servers", 0)["server"] = "example.org"
	}), "duplicate key")

	pairs := [][2]string{
		{"final", "Final"},
		{"final", "FINAL"},
		{"server", "ſerver"},
		{"server", "ſERVER"},
		{"kind", "Kind"},
		{"Kind", "Kind"},
		{"host", "Host"},
		{"server", "serve"},
		{"final", "fina1"},
		{"kind", "Kin"},
		{"a", "b"},
	}
	for _, pair := range pairs {
		t.Run(pair[0]+"/"+pair[1], func(t *testing.T) {
			body := withChange(t, func(cfg map[string]any) {
				section(cfg, "route")["example"] = map[string]any{pair[0]: "1", pair[1]: "2"}
			})
			if strings.EqualFold(pair[0], pair[1]) {
				expectRejected(t, body, "duplicate key")
			} else {
				expectAccepted(t, body)
			}
		})
	}
}

// 原生订阅常带 $schema（编辑器用的 JSON Schema 地址），内核不用它：检查放行，
// 并且在交给内核的内容里去掉
func TestLoadCheckedConfigAcceptsSchemaKey(t *testing.T) {
	body := withChange(t, func(cfg map[string]any) {
		cfg["$schema"] = "https://example.com/schema.json"
	})
	checked, err := loadCheckedConfig(writeConfig(t, body))
	if err != nil {
		t.Fatalf("$schema 应放行: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(checked, &cfg); err != nil {
		t.Fatalf("检查后的内容应是 JSON 对象: %v", err)
	}
	if _, ok := cfg["$schema"]; ok {
		t.Fatal("交给内核的内容里不应再有 $schema")
	}
}
