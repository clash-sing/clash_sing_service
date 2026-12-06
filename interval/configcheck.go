package interval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// 启动内核前的配置检查。
//
// 内核在 Windows 上以 LocalSystem 身份运行，配置文件却由 App 以普通用户权限写出，
// 其中节点、DNS 和路由来自订阅。这里只放行 App 会生成的那部分配置，拒绝能让内核
// 写文件、启动外部程序或对外监听的字段。检查通过的内容重新编码，经标准输入交给
// 内核（见各平台的 newSingboxCMD 与 singbox.start），内核读到的就是检查过的内容，
// 不会在检查之后被换掉。
//
// 逐一检查顶层段、log、ntp、experimental、入站和出站本身的字段；节点、DNS、路由
// 内部的字段不逐一检查，只由 checkTree 对整份配置统一拒绝有取值的 netns、protect_path 和折叠后相同的键。

var (
	allowedSections     = stringSet("log", "dns", "ntp", "http_clients", "inbounds", "outbounds", "route", "experimental")
	allowedExperimental = stringSet("cache_file", "clash_api")
	allowedInbounds     = stringSet("tun", "mixed")
	// 与插件生成模型里已建模的出站类型一致
	allowedOutbounds = stringSet(
		"anytls", "block", "direct", "http", "hysteria", "hysteria2", "naive",
		"selector", "shadowsocks", "shadowtls", "snell", "socks", "trojan",
		"tuic", "urltest", "vless", "vmess",
	)
	// 被检查的对象里，键只能是小写 ASCII：内核的 JSON 解码按大小写不敏感匹配字段名，
	// 「Output」这类写法会被当成 output，检查时按原样比较就会漏掉
	plainKey = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// loadSingboxConfig 读取并检查内核配置，返回交给内核的内容。包级变量便于测试替换
var loadSingboxConfig = loadCheckedConfig

func loadCheckedConfig(path string) ([]byte, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var cfg map[string]any
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse sing-box config: %w", err)
	}
	if cfg == nil {
		return nil, errors.New("parse sing-box config: the config must be a JSON object")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("parse sing-box config: unexpected data after the JSON object")
	}
	if err := checkConfig(cfg); err != nil {
		return nil, fmt.Errorf("sing-box config rejected: %w", err)
	}
	return json.Marshal(cfg)
}

func checkConfig(cfg map[string]any) error {
	// $schema 是编辑器用的 JSON Schema 地址，原生订阅常带，内核不用它
	delete(cfg, "$schema")
	if err := checkKeys("config", cfg, allowedSections); err != nil {
		return err
	}
	if log, err := optionalObject(cfg, "log"); err != nil {
		return err
	} else if log != nil {
		if err := checkKeys("log", log, nil); err != nil {
			return err
		}
		if isSet(log["output"]) {
			return errors.New("log.output is not allowed")
		}
	}
	if err := checkNTP(cfg); err != nil {
		return err
	}
	if err := checkExperimental(cfg); err != nil {
		return err
	}
	if err := checkInbounds(cfg); err != nil {
		return err
	}
	if err := checkOutbounds(cfg); err != nil {
		return err
	}
	var path []pathElem
	return checkTree(&path, cfg)
}

// checkNTP 放行只供内核自己取时间的 ntp；write_to_system 会让内核改系统时钟
func checkNTP(cfg map[string]any) error {
	ntp, err := optionalObject(cfg, "ntp")
	if err != nil || ntp == nil {
		return err
	}
	if err := checkKeys("ntp", ntp, nil); err != nil {
		return err
	}
	if value := ntp["write_to_system"]; value != nil {
		if enabled, ok := value.(bool); !ok || enabled {
			return fmt.Errorf("ntp.write_to_system must be false: %v", value)
		}
	}
	return nil
}

// checkTree 递归检查整份配置的每个对象（含数组里的对象）：
//   - 入站的监听字段、tun 和各处的拨号字段都有 netns（让内核进入另一个网络命名空间）
//     和 protect_path（让内核连接指定的 Unix socket 并交出套接字），出现的位置多，
//     逐段列举容易漏，所以在任何位置有取值都拒绝；内核解码按大小写不敏感匹配字段名，
//     所以按折叠比较键名
//   - 同一对象里拼写不同而折叠后相同的两个键，内核解码时后出现的生效，而重新编码
//     按键排序，可能换掉生效的那一个，所以直接拒绝；拼写完全相同的键在解码成 map 时
//     已经只剩后出现的那个，重新编码后交给内核的也只有这一个
//
// path 是整次遍历共用的路径栈：进入子项时追加一级，正常返回前恢复原长度，路径不随
// 兄弟元素重复复制；只在拒绝时拼成文本，错误文本拼好后直接向上返回，路径栈随之丢弃。
func checkTree(path *[]pathElem, value any) error {
	switch v := value.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		seen := make(map[string]string, len(keys))
		depth := len(*path)
		for _, key := range keys {
			*path = append((*path)[:depth], pathElem{key: key})
			folded := foldKey(key)
			if other, ok := seen[folded]; ok {
				return fmt.Errorf("%s: duplicate key %q and %q", formatPath(*path), other, key)
			}
			seen[folded] = key
			if (strings.EqualFold(key, "netns") || strings.EqualFold(key, "protect_path")) && isSet(v[key]) {
				return fmt.Errorf("%s is not allowed", formatPath(*path))
			}
			if err := checkTree(path, v[key]); err != nil {
				return err
			}
		}
		*path = (*path)[:depth]
	case []any:
		depth := len(*path)
		for i, item := range v {
			*path = append((*path)[:depth], pathElem{index: i, isIndex: true})
			if err := checkTree(path, item); err != nil {
				return err
			}
		}
		*path = (*path)[:depth]
	}
	return nil
}

// pathElem 是配置里的一级路径：对象的键，或数组的下标
type pathElem struct {
	key     string
	index   int
	isIndex bool
}

// formatPath 把路径拼成 dns.servers[0].netns 的形式
func formatPath(path []pathElem) string {
	var b strings.Builder
	for i, elem := range path {
		if elem.isIndex {
			b.WriteByte('[')
			b.WriteString(strconv.Itoa(elem.index))
			b.WriteByte(']')
			continue
		}
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(elem.key)
	}
	return b.String()
}

// foldKey 把每个字符换成它的简单大小写折叠环里最小的字符：
// foldKey(a) == foldKey(b) 与 strings.EqualFold(a, b) 等价，可以用作 map 的键
func foldKey(key string) string {
	var b strings.Builder
	b.Grow(len(key))
	for _, r := range key {
		smallest := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			if f < smallest {
				smallest = f
			}
		}
		b.WriteRune(smallest)
	}
	return b.String()
}

func checkExperimental(cfg map[string]any) error {
	experimental, err := optionalObject(cfg, "experimental")
	if err != nil || experimental == nil {
		return err
	}
	if err := checkKeys("experimental", experimental, allowedExperimental); err != nil {
		return err
	}
	if cacheFile, err := optionalObject(experimental, "cache_file"); err != nil {
		return err
	} else if cacheFile != nil {
		if err := checkKeys("experimental.cache_file", cacheFile, nil); err != nil {
			return err
		}
		if isSet(cacheFile["path"]) {
			return errors.New("experimental.cache_file.path is not allowed")
		}
	}
	clashAPI, err := optionalObject(experimental, "clash_api")
	if err != nil || clashAPI == nil {
		return err
	}
	if err := checkKeys("experimental.clash_api", clashAPI, nil); err != nil {
		return err
	}
	if isSet(clashAPI["external_ui"]) {
		return errors.New("experimental.clash_api.external_ui is not allowed")
	}
	if controller, ok := clashAPI["external_controller"]; ok && isSet(controller) {
		address, _ := controller.(string)
		host, _, err := net.SplitHostPort(address)
		if err != nil || !isLoopback(host) {
			return fmt.Errorf("experimental.clash_api.external_controller must be a loopback address: %v", controller)
		}
	}
	return nil
}

func checkInbounds(cfg map[string]any) error {
	inbounds, err := objectList(cfg, "inbounds")
	if err != nil {
		return err
	}
	for i, inbound := range inbounds {
		name := fmt.Sprintf("inbounds[%d]", i)
		if err := checkKeys(name, inbound, nil); err != nil {
			return err
		}
		inboundType, _ := inbound["type"].(string)
		if !allowedInbounds[inboundType] {
			return fmt.Errorf("%s: inbound type %q is not allowed", name, inboundType)
		}
		// App 不给入站写 tls；入站 tls 的 acme 等证书来源会让内核写证书文件、
		// 在所有网卡上监听验证端口，不受 listen 约束
		if isSet(inbound["tls"]) {
			return fmt.Errorf("%s.tls is not allowed", name)
		}
		if inboundType == "mixed" {
			listen, _ := inbound["listen"].(string)
			if !isLoopback(listen) {
				return fmt.Errorf("%s: mixed inbound must listen on a loopback address", name)
			}
		}
	}
	return nil
}

func checkOutbounds(cfg map[string]any) error {
	outbounds, err := objectList(cfg, "outbounds")
	if err != nil {
		return err
	}
	for i, outbound := range outbounds {
		name := fmt.Sprintf("outbounds[%d]", i)
		if err := checkKeys(name, outbound, nil); err != nil {
			return err
		}
		outboundType, _ := outbound["type"].(string)
		if !allowedOutbounds[outboundType] {
			return fmt.Errorf("%s: outbound type %q is not allowed", name, outboundType)
		}
	}
	return nil
}

// checkKeys 要求对象的键都是小写 ASCII；allowed 不为 nil 时，键还必须在其中
func checkKeys(name string, object map[string]any, allowed map[string]bool) error {
	for key := range object {
		if !plainKey.MatchString(key) {
			return fmt.Errorf("%s: unexpected key %q", name, key)
		}
		if allowed != nil && !allowed[key] {
			return fmt.Errorf("%s: section %q is not allowed", name, key)
		}
	}
	return nil
}

func optionalObject(parent map[string]any, key string) (map[string]any, error) {
	value, ok := parent[key]
	if !ok || value == nil {
		return nil, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an object", key)
	}
	return object, nil
}

func objectList(parent map[string]any, key string) ([]map[string]any, error) {
	value, ok := parent[key]
	if !ok || value == nil {
		return nil, nil
	}
	items, ok := value.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list", key)
	}
	objects := make([]map[string]any, 0, len(items))
	for i, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be an object", key, i)
		}
		objects = append(objects, object)
	}
	return objects, nil
}

// isSet 判断字段是否有实际取值：缺省、null 和空字符串都算没有
func isSet(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	default:
		return true
	}
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func stringSet(values ...string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}
